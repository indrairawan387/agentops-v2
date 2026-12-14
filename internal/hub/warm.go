package hub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// V2.6 warm-keeping readiness. Warm-keeping is OFF by default (Q7) and this
// endpoint only records the switch + daily brake; it never wakes an agent.
// The 40 wakes/agent/day cap cannot be loosened from chat or the web UI.

const warmCostNote = "estimasi biaya; tidak ada bangun atau tagihan nyata dari endpoint ini"

type WarmAgentUsage struct {
	AgentID          string `json:"agent_id"`
	Name             string `json:"name"`
	Role             string `json:"role"`
	WakesToday       int    `json:"wakes_today"`
	LimitPerDay      int    `json:"limit_per_day"`
	Remaining        int    `json:"remaining"`
	EstimatedCostIDR int64  `json:"estimated_cost_idr"`
}

type WarmKeepingView struct {
	SchemaVersion       int              `json:"schema_version"`
	Enabled             bool             `json:"enabled"`
	DefaultOff          bool             `json:"default_off"`
	LimitPerAgentPerDay int              `json:"limit_per_agent_per_day"`
	DateWIB             string           `json:"date_wib"`
	Timezone            string           `json:"timezone"`
	CostPerWakeIDR      int64            `json:"cost_per_wake_idr"`
	CostNote            string           `json:"cost_note"`
	TotalWakesToday     int              `json:"total_wakes_today"`
	EstimatedCostIDR    int64            `json:"estimated_cost_idr"`
	ChangedAt           time.Time        `json:"changed_at,omitempty"`
	ChangedBy           string           `json:"changed_by,omitempty"`
	Reason              string           `json:"reason,omitempty"`
	ActivatesAgents     bool             `json:"activates_agents"`
	Agents              []WarmAgentUsage `json:"agents"`
}

type warmKeepingReq struct {
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason,omitempty"`
}

func (h *Hub) warmKeepingViewLocked(now time.Time) WarmKeepingView {
	day := now.In(wibLocation).Format("2006-01-02")
	limit := h.cfg.KeepaliveDailyLimit
	if limit <= 0 {
		limit = 40
	}
	agents := make([]WarmAgentUsage, 0, len(rolloutSeeds()))
	total := 0
	for _, s := range rolloutSeeds() {
		used := 0
		if perDay := h.keepaliveUsage[s.ID]; perDay != nil {
			used = perDay[day]
		}
		remaining := limit - used
		if remaining < 0 {
			remaining = 0
		}
		cost := int64(used) * h.cfg.WarmKeepCostPerWakeIDR
		total += used
		agents = append(agents, WarmAgentUsage{
			AgentID:          s.ID,
			Name:             s.Name,
			Role:             s.Role,
			WakesToday:       used,
			LimitPerDay:      limit,
			Remaining:        remaining,
			EstimatedCostIDR: cost,
		})
	}
	return WarmKeepingView{
		SchemaVersion:       1,
		Enabled:             h.warmKeepingEnabled,
		DefaultOff:          true,
		LimitPerAgentPerDay: limit,
		DateWIB:             day,
		Timezone:            wibZoneName,
		CostPerWakeIDR:      h.cfg.WarmKeepCostPerWakeIDR,
		CostNote:            warmCostNote,
		TotalWakesToday:     total,
		EstimatedCostIDR:    int64(total) * h.cfg.WarmKeepCostPerWakeIDR,
		ChangedAt:           h.warmKeepingChangedAt,
		ChangedBy:           h.warmKeepingChangedBy,
		Reason:              h.warmKeepingReason,
		ActivatesAgents:     false,
		Agents:              agents,
	}
}

func (h *Hub) WarmKeepingView(now time.Time) WarmKeepingView {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.warmKeepingViewLocked(now)
}

func (h *Hub) SetWarmKeeping(enabled bool, actor, reason string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now().UTC()
	old := h.warmKeepingEnabled
	h.warmKeepingEnabled = enabled
	h.warmKeepingChangedAt = now
	h.warmKeepingChangedBy = actor
	h.warmKeepingReason = strings.TrimSpace(reason)
	h.appendAuditLocked("web", actor, "warm_keeping.set", "warm_keeping",
		fmt.Sprintf("%t->%t reason=%s activates_agents=false", old, enabled, h.warmKeepingReason), now)
	_ = h.saveStateLocked()
	return nil
}

// TryWarmKeepWake records one warm-keeping wake against the WIB-day brake.
// It returns allowed, usedToday and a machine reason. It never creates a
// waiter, never changes presence and never contacts an agent.
func (h *Hub) TryWarmKeepWake(agentID string, now time.Time) (bool, int, string) {
	if _, _, _, ok := rolloutAgentName(agentID); !ok {
		return false, 0, "unknown_agent"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.warmKeepingEnabled {
		used := 0
		if perDay := h.keepaliveUsage[agentID]; perDay != nil {
			used = perDay[now.In(wibLocation).Format("2006-01-02")]
		}
		return false, used, "warm_keeping_disabled"
	}
	ok, used := h.allowKeepaliveWakeLocked(agentID, now)
	if !ok {
		return false, used, "daily_limit_reached"
	}
	_ = h.saveStateLocked()
	return true, used, "allowed"
}

func (h *Hub) handleWebWarmKeeping(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if _, ok := h.authenticateWebSession(r); !ok {
			h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok":   true,
			"data": h.WarmKeepingView(time.Now()),
		})

	case http.MethodPost:
		sess, ok := h.requirePasskeySession(w, r)
		if !ok {
			return
		}
		if !h.requireCSRF(w, r) {
			return
		}
		var req warmKeepingReq
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
			return
		}
		reason := strings.TrimSpace(req.Reason)
		if len(reason) > 300 {
			reason = truncateRunes(reason, 300)
		}
		if err := h.SetWarmKeeping(req.Enabled, sess.User, reason); err != nil {
			h.writeError(w, http.StatusInternalServerError, "WEB_WARM_KEEPING_FAILED", "cannot update warm-keeping")
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok":   true,
			"data": h.WarmKeepingView(time.Now()),
			"note": "sakelar kesiapan saja; tidak membangunkan agen",
		})

	default:
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
	}
}
