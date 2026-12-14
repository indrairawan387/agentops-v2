package hub

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Daily report (PRD 5.7): Captain summary + per-agent counts for one WIB day.
// Counts and identifiers only — never message bodies or secrets.

func (h *Hub) handleWebDailyReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	dateStr := strings.TrimSpace(r.URL.Query().Get("date"))
	if dateStr == "" {
		dateStr = time.Now().In(wibLocation).Format("2006-01-02")
	}
	day, err := time.ParseInLocation("2006-01-02", dateStr, wibLocation)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "date must be YYYY-MM-DD")
		return
	}
	start := day.UTC()
	end := day.AddDate(0, 0, 1).UTC()
	inWindow := func(t time.Time) bool {
		return !t.IsZero() && !t.Before(start) && t.Before(end)
	}

	deliveryStates := []string{
		string(DeliveryQueued), string(DeliveryLeased), string(DeliveryReceived),
		string(DeliveryReplied), string(DeliveryFailed), string(DeliveryExpired),
	}
	newCounts := func() map[string]int {
		m := make(map[string]int, len(deliveryStates))
		for _, st := range deliveryStates {
			m[st] = 0
		}
		return m
	}

	now := time.Now().UTC()
	h.mu.Lock()
	captain := DailyCaptainSummary{DeliveryCounts: newCounts()}

	for _, m := range h.messages {
		if inWindow(m.CreatedAt) {
			captain.Messages++
		}
	}
	for _, d := range h.taskDrafts {
		if d != nil && inWindow(d.CreatedAt) {
			captain.Drafts++
		}
	}
	for _, dlv := range h.deliveries {
		if dlv != nil && inWindow(dlv.CreatedAt) {
			captain.DeliveryCounts[string(dlv.State)]++
		}
	}
	for _, ap := range h.approvals {
		if ap == nil {
			continue
		}
		if inWindow(ap.CreatedAt) {
			captain.ApprovalsCreated++
		}
		if inWindow(ap.DecidedAt) {
			captain.ApprovalsDecided++
		}
		if ap.Status == ApprovalPending {
			captain.PendingApprovals++
		}
	}

	agentIDs := make([]string, 0, len(h.agents))
	for id := range h.agents {
		agentIDs = append(agentIDs, id)
	}
	sort.Strings(agentIDs)

	agents := make([]DailyAgentReport, 0, len(agentIDs))
	for _, id := range agentIDs {
		ag := h.agents[id]
		rep := DailyAgentReport{AgentID: id, DeliveriesByState: newCounts()}
		if ag != nil {
			rep.Name = ag.Name
		}
		for _, m := range h.messages {
			if m.SenderID == id && inWindow(m.CreatedAt) {
				rep.MessagesSent++
			}
		}
		for _, d := range h.taskDrafts {
			// A DM draft thread (dm_<agent>) is attributable to that agent.
			if d != nil && d.ThreadID == "dm_"+id && inWindow(d.CreatedAt) {
				rep.Drafts++
			}
		}
		for _, dlv := range h.deliveries {
			if dlv != nil && dlv.AgentID == id && inWindow(dlv.CreatedAt) {
				rep.Deliveries++
				rep.DeliveriesByState[string(dlv.State)]++
			}
		}
		for _, ap := range h.approvals {
			if ap == nil {
				continue
			}
			if ap.CreatedBy == id && inWindow(ap.CreatedAt) {
				rep.ApprovalsCreated++
			}
			if ap.DecidedBy == id && inWindow(ap.DecidedAt) {
				rep.ApprovalsDecided++
			}
		}
		agents = append(agents, rep)
	}
	h.mu.Unlock()

	captain.Summary = fmt.Sprintf("%d pesan, %d draf, %d persetujuan dibuat, %d diputus, %d masih menunggu",
		captain.Messages, captain.Drafts, captain.ApprovalsCreated, captain.ApprovalsDecided, captain.PendingApprovals)

	report := DailyReport{
		Date:           dateStr,
		Timezone:       wibZoneName,
		WindowStart:    start,
		WindowEnd:      end,
		WindowStartWIB: formatWIB(start),
		WindowEndWIB:   formatWIB(end),
		Captain:        captain,
		Agents:         agents,
		GeneratedAt:    now,
	}

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":   true,
		"data": report,
	})
}
