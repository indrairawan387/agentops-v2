package hub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// V2.6 rollout readiness. This registry is a *readiness label* only: changing
// a status here never registers a checker token, never touches path_mode and
// never opens a wait. Real activation remains behind the separate gate
// (Indra + Arlo/R.A.V.E.N.) and the existing agent control endpoints.

type RolloutStatus string

const (
	RolloutBelum    RolloutStatus = "belum"
	RolloutBayangan RolloutStatus = "bayangan"
	RolloutAktif    RolloutStatus = "aktif"
	RolloutRollback RolloutStatus = "rollback"
)

func validRolloutStatus(s RolloutStatus) bool {
	switch s {
	case RolloutBelum, RolloutBayangan, RolloutAktif, RolloutRollback:
		return true
	}
	return false
}

// RolloutState is persisted per agent. Status is the readiness label; it is
// explicitly not proof that a token/wait exists.
type RolloutState struct {
	AgentID    string        `json:"agent_id"`
	Name       string        `json:"name"`
	Role       string        `json:"role"`
	Core       bool          `json:"core"`
	RealActive bool          `json:"real_active"`
	Group      int           `json:"group"` // 0 for the 4 core, 1..3 for Q6 groups
	GroupName  string        `json:"group_name,omitempty"`
	Order      int           `json:"order"`
	Status     RolloutStatus `json:"status"`
	UpdatedAt  time.Time     `json:"updated_at,omitempty"`
	UpdatedBy  string        `json:"updated_by,omitempty"`
	Reason     string        `json:"reason,omitempty"`
}

type RolloutGroupView struct {
	Group int      `json:"group"`
	Name  string   `json:"name"`
	Order []string `json:"order"`
}

type RolloutView struct {
	SchemaVersion      int                `json:"schema_version"`
	TotalAgents        int                `json:"total_agents"`
	CoreActive         int                `json:"core_active"`
	PendingRealRollout int                `json:"pending_real_rollout"`
	ReadinessActive    int                `json:"readiness_active"`
	ReadinessOnly      bool               `json:"readiness_only"`
	ActivatesTokens    bool               `json:"activates_tokens"`
	ActivatesWait      bool               `json:"activates_wait"`
	Label              string             `json:"label"`
	Q6Groups           []RolloutGroupView `json:"q6_groups"`
	Agents             []RolloutState     `json:"agents"`
	StatusCounts       map[string]int     `json:"status_counts"`
}

type rolloutSeed struct {
	ID    string
	Name  string
	Role  string
	Group int
	Order int
}

var rolloutCoreSeed = []rolloutSeed{
	{ID: "camisado", Name: "Camisado", Role: "Orkestrator", Group: 0, Order: 1},
	{ID: "pixel", Name: "Pixel", Role: "Planner", Group: 0, Order: 2},
	{ID: "grey", Name: "Grey", Role: "Builder", Group: 0, Order: 3},
	{ID: "arlo", Name: "Arlo", Role: "Verifier", Group: 0, Order: 4},
}

// rolloutQ6Seed follows PRD Q6 exactly:
// (Astra, Arka, Lyra) -> (R.A.S.Y.A, A.L.V.A, O.R.I.O.N) -> (R.A.V.E.N., Zeta).
var rolloutQ6Seed = []rolloutSeed{
	{ID: "astra", Name: "Astra", Role: "Researcher", Group: 1, Order: 1},
	{ID: "arka", Name: "Arka", Role: "Data", Group: 1, Order: 2},
	{ID: "lyra", Name: "Lyra", Role: "Infra", Group: 1, Order: 3},
	{ID: "rasya", Name: "R.A.S.Y.A", Role: "UI/UX", Group: 2, Order: 1},
	{ID: "alva", Name: "A.L.V.A", Role: "Finance", Group: 2, Order: 2},
	{ID: "orion", Name: "O.R.I.O.N", Role: "Monitor", Group: 2, Order: 3},
	{ID: "raven", Name: "R.A.V.E.N.", Role: "Security", Group: 3, Order: 1},
	{ID: "zeta", Name: "Zeta", Role: "Sandbox", Group: 3, Order: 2},
}

var rolloutGroupNames = map[int]string{
	1: "Kelompok 1 (Astra, Arka, Lyra)",
	2: "Kelompok 2 (R.A.S.Y.A, A.L.V.A, O.R.I.O.N)",
	3: "Kelompok 3 (R.A.V.E.N., Zeta)",
}

func rolloutSeeds() []rolloutSeed {
	out := make([]rolloutSeed, 0, len(rolloutCoreSeed)+len(rolloutQ6Seed))
	out = append(out, rolloutCoreSeed...)
	out = append(out, rolloutQ6Seed...)
	return out
}

func rolloutAgentName(id string) (name, role string, core bool, ok bool) {
	for _, s := range rolloutCoreSeed {
		if s.ID == id {
			return s.Name, s.Role, true, true
		}
	}
	for _, s := range rolloutQ6Seed {
		if s.ID == id {
			return s.Name, s.Role, false, true
		}
	}
	return "", "", false, false
}

// ensureRolloutLocked fills in defaults for any missing agent while preserving
// labels already stored on disk. The 4 core agents default to aktif because
// they are the already-running pilot; the 8 remaining agents default to belum.
func (h *Hub) ensureRolloutLocked() {
	if h.rollout == nil {
		h.rollout = make(map[string]*RolloutState)
	}
	for _, s := range rolloutCoreSeed {
		if h.rollout[s.ID] == nil {
			h.rollout[s.ID] = &RolloutState{
				AgentID:    s.ID,
				Name:       s.Name,
				Role:       s.Role,
				Core:       true,
				RealActive: true,
				Group:      s.Group,
				Order:      s.Order,
				Status:     RolloutAktif,
			}
		}
	}
	for _, s := range rolloutQ6Seed {
		if h.rollout[s.ID] == nil {
			h.rollout[s.ID] = &RolloutState{
				AgentID:   s.ID,
				Name:      s.Name,
				Role:      s.Role,
				Core:      false,
				Group:     s.Group,
				GroupName: rolloutGroupNames[s.Group],
				Order:     s.Order,
				Status:    RolloutBelum,
			}
		}
	}
	// Normalize older/corrupt persisted labels instead of trusting them.
	for _, s := range rolloutSeeds() {
		st := h.rollout[s.ID]
		if st == nil {
			continue
		}
		if !validRolloutStatus(st.Status) {
			if s.Group == 0 {
				st.Status = RolloutAktif
			} else {
				st.Status = RolloutBelum
			}
		}
		st.AgentID = s.ID
		st.Name = s.Name
		st.Role = s.Role
		st.Core = s.Group == 0
		st.RealActive = st.Core
		st.Group = s.Group
		st.Order = s.Order
		if s.Group != 0 {
			st.GroupName = rolloutGroupNames[s.Group]
		}
	}
}

func (h *Hub) rolloutViewLocked() RolloutView {
	h.ensureRolloutLocked()

	statusCounts := map[string]int{
		string(RolloutBelum):    0,
		string(RolloutBayangan): 0,
		string(RolloutAktif):    0,
		string(RolloutRollback): 0,
	}
	agents := make([]RolloutState, 0, len(rolloutSeeds()))
	coreActive := 0
	readinessActive := 0
	for _, s := range rolloutSeeds() {
		st := h.rollout[s.ID]
		if st == nil {
			continue
		}
		// RealActive is a property of the 4 core pilot agents only. The
		// readiness endpoint cannot grant it to the 8 remaining agents, and a
		// readiness label on a core agent does not deactivate its real token
		// or wait either.
		st.Core = s.Group == 0
		st.RealActive = st.Core
		if st.Core {
			coreActive++
		}
		if !st.Core && st.Status == RolloutAktif {
			readinessActive++
		}
		statusCounts[string(st.Status)]++
		agents = append(agents, *st)
	}

	pendingReal := len(rolloutQ6Seed) // 8 agents still awaiting real rollout
	view := RolloutView{
		SchemaVersion:      1,
		TotalAgents:        len(agents),
		CoreActive:         coreActive,
		PendingRealRollout: pendingReal,
		ReadinessActive:    readinessActive,
		ReadinessOnly:      true,
		ActivatesTokens:    false,
		ActivatesWait:      false,
		Q6Groups: []RolloutGroupView{
			{Group: 1, Name: rolloutGroupNames[1], Order: []string{"astra", "arka", "lyra"}},
			{Group: 2, Name: rolloutGroupNames[2], Order: []string{"rasya", "alva", "orion"}},
			{Group: 3, Name: rolloutGroupNames[3], Order: []string{"raven", "zeta"}},
		},
		Agents:       agents,
		StatusCounts: statusCounts,
	}
	view.Label = fmt.Sprintf("%d aktif nyata (inti) · %d agen menunggu rollout nyata · status kesiapan saja",
		view.CoreActive, view.PendingRealRollout)
	return view
}

func (h *Hub) RolloutView() RolloutView {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.rolloutViewLocked()
}

type rolloutStatusReq struct {
	AgentID string `json:"agent_id"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

func (h *Hub) setRolloutStatusLocked(agentID string, status RolloutStatus, actor, reason string, now time.Time) error {
	name, role, core, ok := rolloutAgentName(agentID)
	if !ok {
		return fmt.Errorf("unknown rollout agent: %s", agentID)
	}
	if !validRolloutStatus(status) {
		return fmt.Errorf("invalid rollout status: %s", status)
	}
	h.ensureRolloutLocked()
	st := h.rollout[agentID]
	old := st.Status
	st.Status = status
	st.UpdatedAt = now.UTC()
	st.UpdatedBy = actor
	st.Reason = reason
	// Registry metadata stays authoritative; the readiness endpoint must not
	// be able to flip Core/RealActive for the 8 remaining agents.
	st.Core = core
	st.Name = name
	st.Role = role
	h.appendAuditLocked("web", actor, "rollout.status", agentID,
		fmt.Sprintf("%s->%s reason=%s readiness_only=true", old, status, reason), now)
	_ = h.saveStateLocked()
	return nil
}

func (h *Hub) handleWebRollout(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if _, ok := h.authenticateWebSession(r); !ok {
			h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "data": h.RolloutView()})

	case http.MethodPost:
		sess, ok := h.requirePasskeySession(w, r)
		if !ok {
			return
		}
		if !h.requireCSRF(w, r) {
			return
		}
		var req rolloutStatusReq
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
			return
		}
		agentID := strings.ToLower(strings.TrimSpace(req.AgentID))
		status := RolloutStatus(strings.ToLower(strings.TrimSpace(req.Status)))
		reason := strings.TrimSpace(req.Reason)
		if agentID == "" {
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "agent_id is required")
			return
		}
		if !validRolloutStatus(status) {
			h.writeError(w, http.StatusBadRequest, "WEB_ROLLOUT_STATUS_INVALID", "status must be belum|bayangan|aktif|rollback")
			return
		}
		if len(reason) > 300 {
			reason = truncateRunes(reason, 300)
		}

		h.mu.Lock()
		if _, _, _, known := rolloutAgentName(agentID); !known {
			h.mu.Unlock()
			h.writeError(w, http.StatusNotFound, ErrNotFound, "agent not in rollout registry")
			return
		}
		if err := h.setRolloutStatusLocked(agentID, status, sess.User, reason, time.Now()); err != nil {
			h.mu.Unlock()
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, err.Error())
			return
		}
		view := h.rolloutViewLocked()
		h.mu.Unlock()

		h.writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok":   true,
			"data": view,
			"note": "status kesiapan disimpan; token dan wait nyata tidak diaktifkan",
		})

	default:
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
	}
}
