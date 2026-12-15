package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Wake-state (Fase A): pending count + cursor only, never message body.
// Cursor is a hash of the sorted pending delivery IDs, so it changes
// exactly when the pending set changes and reveals nothing about content.
func wakeCursor(ids []string) string {
	if len(ids) == 0 {
		return "cur_empty"
	}
	sum := sha256.Sum256([]byte(strings.Join(ids, ",")))
	return "cur_" + hex.EncodeToString(sum[:8])
}

func (h *Hub) handleWakeState(w http.ResponseWriter, r *http.Request, agentID string) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	// Checker token of this agent only; another agent's checker is 403.
	if cred.Scope != ScopeHubWait || cred.SubjectID != agentID {
		h.rejectForbiddenAndAudit(w, cred, "wake_state.forbidden", agentID, "scope="+string(cred.Scope))
		return
	}
	h.mu.Lock()
	ag, exists := h.agents[agentID]
	if !exists {
		h.mu.Unlock()
		writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
		return
	}
	paused := ag.Paused
	var ids []string
	var items []map[string]string
	kinds := map[string]bool{}
	var oldest time.Time
	for _, d := range h.deliveries {
		if d.AgentID != agentID {
			continue
		}
		if d.State != DeliveryQueued && d.State != DeliveryLeased {
			continue
		}
		// Anti-loop: never wake an agent for its own message.
		if msg, ok := h.messages[d.MessageID]; ok && msg.SenderID == agentID {
			continue
		}
		ids = append(ids, d.ID)
		items = append(items, map[string]string{"delivery_id": d.ID, "message_id": d.MessageID, "thread_id": d.ThreadID, "kind": d.Kind})
		kinds[d.Kind] = true
		if oldest.IsZero() || d.CreatedAt.Before(oldest) {
			oldest = d.CreatedAt
		}
	}
	h.mu.Unlock()
	sort.Strings(ids)
	cursor := wakeCursor(ids)
	kindList := make([]string, 0, len(kinds))
	for k := range kinds {
		kindList = append(kindList, k)
	}
	sort.Strings(kindList)
	// Kill switch: paused agent reports no wake, cursor still honest.
	pending := len(ids)
	if paused {
		pending = 0
	}
	w.Header().Set("Cache-Control", "no-store")
	data := map[string]interface{}{
		"agent_id":      agentID,
		"pending_count": pending,
		"cursor":        cursor,
		"changed":       r.URL.Query().Get("cursor") != cursor,
		"kinds":         kindList,
		"items":         items,
		"paused":        paused,
		"server_time":   time.Now().UTC(),
	}
	if !oldest.IsZero() {
		data["oldest_pending_at"] = oldest
	}
	writeJSON(w, http.StatusOK, APIResponse{OK: true, Data: data})
}
