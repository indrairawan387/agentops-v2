package hub

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Internal calendar (PRD 5.7). Stored in UTC, always rendered as WIB.
var wibLocation = time.FixedZone("WIB", 7*60*60)

const wibZoneName = "Asia/Jakarta"

func formatWIB(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(wibLocation).Format("2006-01-02 15:04") + " WIB"
}

func calendarEventView(ev CalendarEvent) CalendarEventView {
	return CalendarEventView{
		CalendarEvent: ev,
		Timezone:      wibZoneName,
		StartWIB:      formatWIB(ev.StartAt),
		EndWIB:        formatWIB(ev.EndAt),
	}
}

// parseCalendarTime accepts RFC3339 (with explicit offset) or a naive local
// value interpreted as Asia/Jakarta (WIB).
func parseCalendarTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errFileBadPath
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, wibLocation); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, errFileBadPath
}

type calendarEventReq struct {
	Title   string `json:"title"`
	Notes   string `json:"notes"`
	StartAt string `json:"start_at"`
	EndAt   string `json:"end_at,omitempty"`
}

func removeString(in []string, target string) []string {
	out := in[:0]
	for _, v := range in {
		if v != target {
			out = append(out, v)
		}
	}
	return out
}

func (h *Hub) handleWebCalendarEvents(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleCalendarList(w, r)
	case http.MethodPost:
		h.handleCalendarCreate(w, r)
	case http.MethodDelete:
		h.handleCalendarDelete(w, r)
	default:
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
	}
}

func (h *Hub) handleCalendarList(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	h.mu.Lock()
	events := make([]CalendarEvent, 0, len(h.calendarEvents))
	for _, id := range h.calendarOrder {
		if ev := h.calendarEvents[id]; ev != nil {
			events = append(events, *ev)
		}
	}
	h.mu.Unlock()

	sort.Slice(events, func(i, j int) bool {
		if !events[i].StartAt.Equal(events[j].StartAt) {
			return events[i].StartAt.Before(events[j].StartAt)
		}
		return events[i].ID < events[j].ID
	})

	views := make([]CalendarEventView, 0, len(events))
	for _, ev := range events {
		views = append(views, calendarEventView(ev))
	}

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]interface{}{
			"events":   views,
			"count":    len(views),
			"timezone": wibZoneName,
			"label":    "WIB",
		},
	})
}

func (h *Hub) handleCalendarCreate(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authenticateWebSession(r)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if r.Header.Get("X-AgentOps-CSRF") != "1" {
		h.writeError(w, http.StatusForbidden, "WEB_CSRF_REQUIRED", "missing or invalid X-AgentOps-CSRF header")
		return
	}

	var req calendarEventReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "title is required")
		return
	}
	if len([]rune(title)) > 200 {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "title too long")
		return
	}
	notes := strings.TrimSpace(req.Notes)
	if len(notes) > 4096 {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "notes too long")
		return
	}
	start, err := parseCalendarTime(req.StartAt)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "start_at must be RFC3339 or YYYY-MM-DDTHH:MM (WIB)")
		return
	}
	var end time.Time
	if strings.TrimSpace(req.EndAt) != "" {
		end, err = parseCalendarTime(req.EndAt)
		if err != nil {
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "end_at must be RFC3339 or YYYY-MM-DDTHH:MM (WIB)")
			return
		}
		if end.Before(start) {
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "end_at must not be before start_at")
			return
		}
	}

	now := time.Now().UTC()
	h.mu.Lock()
	if h.calendarEvents == nil {
		h.calendarEvents = make(map[string]*CalendarEvent)
	}
	if len(h.calendarEvents) >= h.cfg.CalendarMaxEvents {
		h.mu.Unlock()
		h.writeError(w, http.StatusConflict, "WEB_CONFLICT", "calendar event limit reached")
		return
	}
	ev := &CalendarEvent{
		ID:        h.nextUniqueID("cal"),
		Title:     title,
		Notes:     notes,
		StartAt:   start,
		EndAt:     end,
		CreatedAt: now,
		CreatedBy: sess.User,
	}
	h.calendarEvents[ev.ID] = ev
	h.calendarOrder = append(h.calendarOrder, ev.ID)
	h.appendEventLocked("calendar.changed", "", sess.User, "created:"+ev.ID, now)
	_ = h.saveStateLocked()
	view := calendarEventView(*ev)
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "data": view})
}

func (h *Hub) handleCalendarDelete(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authenticateWebSession(r)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if r.Header.Get("X-AgentOps-CSRF") != "1" {
		h.writeError(w, http.StatusForbidden, "WEB_CSRF_REQUIRED", "missing or invalid X-AgentOps-CSRF header")
		return
	}

	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		id = strings.TrimPrefix(r.URL.Path, "/api/v2/web/calendar/events/")
		id = strings.Trim(strings.TrimSpace(id), "/")
	}
	if id == "" {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "event id is required")
		return
	}

	now := time.Now().UTC()
	h.mu.Lock()
	if _, exists := h.calendarEvents[id]; !exists {
		h.mu.Unlock()
		h.writeError(w, http.StatusNotFound, ErrNotFound, "calendar event not found")
		return
	}
	delete(h.calendarEvents, id)
	h.calendarOrder = removeString(h.calendarOrder, id)
	h.appendEventLocked("calendar.changed", "", sess.User, "deleted:"+id, now)
	_ = h.saveStateLocked()
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "data": map[string]string{"deleted": id}})
}
