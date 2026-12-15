package hub

import (
	"net/http"
	"sort"
	"time"
)

// Per-agent latency: send->ack (received) and send->reply, from delivery
// timestamps. Admin only; counts and durations, never message body.
//
// Optional ?since=<RFC3339>: only deliveries created at/after that time are
// counted, so a fresh latency test is not polluted by dirty historical data.
func (h *Hub) handleLatency(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeAdmin {
		h.rejectForbiddenAndAudit(w, cred, "latency.forbidden", "/api/v2/hub/latency", "scope="+string(cred.Scope))
		return
	}
	var since time.Time
	hasSince := false
	if raw := r.URL.Query().Get("since"); raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			t, err = time.Parse(time.RFC3339, raw)
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, ErrBadRequest, "since must be RFC3339")
			return
		}
		since, hasSince = t, true
	}
	type agg struct {
		AgentID    string  `json:"agent_id"`
		Deliveries int     `json:"deliveries"`
		Acked      int     `json:"acked"`
		Replied    int     `json:"replied"`
		AckAvgMs   float64 `json:"ack_avg_ms"`
		AckMaxMs   float64 `json:"ack_max_ms"`
		ReplyAvgMs float64 `json:"reply_avg_ms"`
		ReplyMaxMs float64 `json:"reply_max_ms"`
		ackSum     time.Duration
		replySum   time.Duration
	}
	byAgent := map[string]*agg{}
	h.mu.Lock()
	for _, d := range h.deliveries {
		if hasSince && d.CreatedAt.Before(since) {
			continue
		}
		a := byAgent[d.AgentID]
		if a == nil {
			a = &agg{AgentID: d.AgentID}
			byAgent[d.AgentID] = a
		}
		a.Deliveries++
		if !d.ReceivedAt.IsZero() {
			lat := d.ReceivedAt.Sub(d.CreatedAt)
			a.Acked++
			a.ackSum += lat
			if ms := float64(lat.Milliseconds()); ms > a.AckMaxMs {
				a.AckMaxMs = ms
			}
		}
		if !d.RepliedAt.IsZero() {
			lat := d.RepliedAt.Sub(d.CreatedAt)
			a.Replied++
			a.replySum += lat
			if ms := float64(lat.Milliseconds()); ms > a.ReplyMaxMs {
				a.ReplyMaxMs = ms
			}
		}
	}
	h.mu.Unlock()
	out := make([]*agg, 0, len(byAgent))
	for _, a := range byAgent {
		if a.Acked > 0 {
			a.AckAvgMs = float64(a.ackSum.Milliseconds()) / float64(a.Acked)
		}
		if a.Replied > 0 {
			a.ReplyAvgMs = float64(a.replySum.Milliseconds()) / float64(a.Replied)
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	w.Header().Set("Cache-Control", "no-store")
	data := map[string]interface{}{"agents": out, "server_time": time.Now().UTC()}
	if hasSince {
		data["since"] = since.UTC().Format(time.RFC3339Nano)
	}
	writeJSON(w, http.StatusOK, APIResponse{OK: true, Data: data})
}
