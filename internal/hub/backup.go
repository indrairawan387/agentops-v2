package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// V2.6 backup/restore readiness. The backup intentionally excludes every
// secret material: checker/admin tokens, passkey credentials, web sessions,
// bootstrap/challenge records and wait leases are never serialized. The
// exported payload is hashed with SHA-256 and a restore refuses a mismatch.

const backupSchemaVersion = 1

type backupPayload struct {
	TaskDrafts         map[string]*TaskDraft     `json:"task_drafts"`
	Approvals          map[string]*Approval      `json:"approvals"`
	ApprovalOrder      []string                  `json:"approval_order"`
	CalendarEvents     map[string]*CalendarEvent `json:"calendar_events"`
	CalendarOrder      []string                  `json:"calendar_order"`
	Rollout            map[string]*RolloutState  `json:"rollout"`
	WarmKeepingEnabled bool                      `json:"warm_keeping_enabled"`
	KeepaliveUsage     map[string]map[string]int `json:"keepalive_usage"`
	NextID             uint64                    `json:"next_id"`
	NextSeq            int64                     `json:"next_seq"`
}

type backupPackage struct {
	SchemaVersion int            `json:"schema_version"`
	CreatedAt     time.Time      `json:"created_at"`
	SHA256        string         `json:"sha256"`
	Payload       *backupPayload `json:"payload"`
	Counts        map[string]int `json:"counts,omitempty"`
	Excluded      []string       `json:"excluded,omitempty"`
}

type backupRestoreReq struct {
	Confirm       bool           `json:"confirm"`
	SHA256        string         `json:"sha256"`
	Backup        *backupPayload `json:"backup"`
	Payload       *backupPayload `json:"payload"`
	SchemaVersion int            `json:"schema_version"`
}

func canonicalBackupBytes(p *backupPayload) ([]byte, error) {
	return json.Marshal(p)
}

func computeBackupHash(p *backupPayload) (string, error) {
	b, err := canonicalBackupBytes(p)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func backupCounts(p *backupPayload) map[string]int {
	if p == nil {
		return map[string]int{"task_drafts": 0, "approvals": 0, "calendar_events": 0}
	}
	return map[string]int{
		"task_drafts":     len(p.TaskDrafts),
		"approvals":       len(p.Approvals),
		"calendar_events": len(p.CalendarEvents),
	}
}

func (h *Hub) buildBackupPayloadLocked() *backupPayload {
	drafts := make(map[string]*TaskDraft, len(h.taskDrafts))
	for id, d := range h.taskDrafts {
		drafts[id] = d
	}
	approvals := make(map[string]*Approval, len(h.approvals))
	for id, a := range h.approvals {
		approvals[id] = a
	}
	events := make(map[string]*CalendarEvent, len(h.calendarEvents))
	for id, ev := range h.calendarEvents {
		events[id] = ev
	}
	rollout := make(map[string]*RolloutState, len(h.rollout))
	for id, st := range h.rollout {
		rollout[id] = st
	}
	usage := make(map[string]map[string]int, len(h.keepaliveUsage))
	for agent, perDay := range h.keepaliveUsage {
		cp := make(map[string]int, len(perDay))
		for day, n := range perDay {
			cp[day] = n
		}
		usage[agent] = cp
	}
	return &backupPayload{
		TaskDrafts:         drafts,
		Approvals:          approvals,
		ApprovalOrder:      append([]string(nil), h.approvalOrder...),
		CalendarEvents:     events,
		CalendarOrder:      append([]string(nil), h.calendarOrder...),
		Rollout:            rollout,
		WarmKeepingEnabled: h.warmKeepingEnabled,
		KeepaliveUsage:     usage,
		NextID:             h.nextID,
		NextSeq:            h.nextSeq,
	}
}

func (h *Hub) handleWebBackupExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.requirePasskeySession(w, r); !ok {
		return
	}

	h.mu.Lock()
	payload := h.buildBackupPayloadLocked()
	canonical, err := canonicalBackupBytes(payload)
	h.mu.Unlock()
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "WEB_BACKUP_EXPORT_FAILED", "cannot encode backup")
		return
	}
	sum := sha256.Sum256(canonical)
	hash := hex.EncodeToString(sum[:])
	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": backupPackage{
			SchemaVersion: backupSchemaVersion,
			CreatedAt:     time.Now().UTC(),
			SHA256:        hash,
			Payload:       payload,
			Counts:        backupCounts(payload),
			Excluded: []string{
				"tokens", "passkeys", "web_sessions", "bootstrap_records",
				"challenges", "wait_sessions", "wait_leases",
			},
		},
	})
}

func (h *Hub) decodeBackupUpload(r *http.Request, w http.ResponseWriter) (*backupPayload, string, bool, error) {
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			return nil, "", false, fmt.Errorf("invalid multipart upload")
		}
		file, _, err := r.FormFile("backup")
		if err != nil {
			file, _, err = r.FormFile("file")
		}
		if err != nil {
			return nil, "", false, fmt.Errorf("backup file is required")
		}
		defer file.Close()
		max := int64(h.cfg.MaxRequestBodyBytes)
		if max <= 0 {
			max = 4 << 20
		}
		raw, err := io.ReadAll(io.LimitReader(file, max+1))
		if err != nil || int64(len(raw)) > max {
			return nil, "", false, fmt.Errorf("backup file too large")
		}
		confirm := strings.EqualFold(r.FormValue("confirm"), "true") ||
			r.Header.Get("X-AgentOps-Confirm") == "restore"
		hash := strings.TrimSpace(r.FormValue("sha256"))

		var pkg backupPackage
		if err := json.Unmarshal(raw, &pkg); err == nil && pkg.Payload != nil {
			if hash == "" {
				hash = pkg.SHA256
			}
			if pkg.SchemaVersion != 0 && pkg.SchemaVersion != backupSchemaVersion {
				return nil, "", false, fmt.Errorf("unsupported backup schema")
			}
			return pkg.Payload, hash, confirm, nil
		}
		var payload backupPayload
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, "", false, fmt.Errorf("invalid backup json")
		}
		return &payload, hash, confirm, nil
	}

	var req backupRestoreReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		return nil, "", false, fmt.Errorf("invalid json")
	}
	payload := req.Backup
	if payload == nil {
		payload = req.Payload
	}
	if payload == nil {
		return nil, "", false, fmt.Errorf("backup payload is required")
	}
	if req.SchemaVersion != 0 && req.SchemaVersion != backupSchemaVersion {
		return nil, "", false, fmt.Errorf("unsupported backup schema")
	}
	return payload, strings.TrimSpace(req.SHA256), req.Confirm, nil
}

func hexHashValid(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (h *Hub) handleWebBackupRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	sess, ok := h.requirePasskeySession(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r) {
		return
	}

	payload, providedHash, confirmed, err := h.decodeBackupUpload(r, w)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, err.Error())
		return
	}
	if !confirmed {
		h.writeError(w, http.StatusBadRequest, "WEB_BACKUP_CONFIRM_REQUIRED",
			"restore requires confirm=true; existing drafts/calendar will be replaced")
		return
	}
	providedHash = strings.ToLower(strings.TrimSpace(providedHash))
	if !hexHashValid(providedHash) {
		h.writeError(w, http.StatusBadRequest, "WEB_BACKUP_HASH_INVALID", "sha256 must be 64 hex characters")
		return
	}
	expected, err := computeBackupHash(payload)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "WEB_BACKUP_HASH_INVALID", "cannot hash backup payload")
		return
	}
	if providedHash != expected {
		h.writeError(w, http.StatusBadRequest, "WEB_BACKUP_HASH_MISMATCH", "backup sha256 does not match payload; nothing restored")
		return
	}

	now := time.Now().UTC()
	h.mu.Lock()
	if payload.TaskDrafts != nil {
		h.taskDrafts = payload.TaskDrafts
	} else {
		h.taskDrafts = make(map[string]*TaskDraft)
	}
	// R.A.V.E.N. S1: a restore must never resurrect or overwrite an
	// approval that has already been decided locally. Decided approvals
	// (approved/rejected/expired) in current state always win over the
	// backup copy, so an old backup cannot replay a one-time approval.
	restoredApprovals := make(map[string]*Approval, len(payload.Approvals))
	for id, ap := range payload.Approvals {
		if ap == nil {
			continue
		}
		// R.A.V.E.N.13 S1: a backup payload must never import a decided
		// approval, not even under a brand-new ID. Any non-pending status
		// from the payload is downgraded: pending while unexpired,
		// expired once past its deadline, with decision fields cleared.
		// A real decision can only be made locally after restore.
		cp := *ap
		if cp.Status != ApprovalPending {
			if !cp.ExpiresAt.IsZero() && !cp.ExpiresAt.After(now) {
				cp.Status = ApprovalExpired
			} else {
				cp.Status = ApprovalPending
			}
			cp.DecidedAt = time.Time{}
			cp.DecidedBy = ""
			cp.Decision = ""
			cp.Reason = ""
		}
		restoredApprovals[id] = &cp
	}
	for id, cur := range h.approvals {
		if cur != nil && cur.Status != ApprovalPending {
			restoredApprovals[id] = cur
		}
	}
	h.approvals = restoredApprovals
	h.approvalOrder = orderedIDs(payload.ApprovalOrder, h.approvals)
	if payload.CalendarEvents != nil {
		h.calendarEvents = payload.CalendarEvents
	} else {
		h.calendarEvents = make(map[string]*CalendarEvent)
	}
	h.calendarOrder = orderedCalendarIDs(payload.CalendarOrder, h.calendarEvents)
	if payload.Rollout != nil {
		h.rollout = payload.Rollout
	}
	// R.A.V.E.N. S2: restore must never lower the warm-keeping daily
	// brake counter. Merge per agent/day taking the maximum, so an old
	// backup cannot reset the 40/day limit.
	if h.keepaliveUsage == nil {
		h.keepaliveUsage = make(map[string]map[string]int)
	}
	for agent, perDay := range payload.KeepaliveUsage {
		if h.keepaliveUsage[agent] == nil {
			h.keepaliveUsage[agent] = make(map[string]int)
		}
		for day, n := range perDay {
			if n > h.keepaliveUsage[agent][day] {
				h.keepaliveUsage[agent][day] = n
			}
		}
	}
	// R.A.V.E.N.13 S2: restore never changes warm-keeping on/off.
	// The payload value is ignored; only an explicit passkey action
	// through the warm-keeping endpoint may toggle it (default off).
	if payload.NextID > h.nextID {
		h.nextID = payload.NextID
	}
	if payload.NextSeq > h.nextSeq {
		h.nextSeq = payload.NextSeq
	}
	h.ensureRolloutLocked()
	counts := backupCounts(payload)
	h.appendAuditLocked("web", sess.User, "backup.restore", "state",
		fmt.Sprintf("sha256=%s drafts=%d approvals=%d calendar=%d",
			expected[:16], counts["task_drafts"], counts["approvals"], counts["calendar_events"]), now)
	h.appendEventLocked("state.restored", "", sess.User, "backup:"+expected[:16], now)
	_ = h.saveStateLocked()
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]interface{}{
			"restored": counts,
			"sha256":   expected,
		},
	})
}

func orderedIDs(order []string, m map[string]*Approval) []string {
	seen := make(map[string]bool, len(m))
	out := make([]string, 0, len(m))
	for _, id := range order {
		if ap, ok := m[id]; ok && ap != nil && !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	missing := make([]string, 0)
	for id, ap := range m {
		if ap != nil && !seen[id] {
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	return append(out, missing...)
}

func orderedCalendarIDs(order []string, m map[string]*CalendarEvent) []string {
	seen := make(map[string]bool, len(m))
	out := make([]string, 0, len(m))
	for _, id := range order {
		if ev, ok := m[id]; ok && ev != nil && !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	missing := make([]string, 0)
	for id, ev := range m {
		if ev != nil && !seen[id] {
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	return append(out, missing...)
}
