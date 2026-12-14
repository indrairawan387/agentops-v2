package hub

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

type persistedPasskey struct {
	CredentialID string    `json:"credential_id"`
	X            string    `json:"x"`
	Y            string    `json:"y"`
	CreatedAt    time.Time `json:"created_at"`
}

type persistedState struct {
	Agents         map[string]*Agent          `json:"agents"`
	Threads        map[string]*Thread         `json:"threads"`
	Messages       map[string]Message         `json:"messages"`
	MessageOrder   []string                   `json:"message_order"`
	Deliveries     map[string]*Delivery       `json:"deliveries"`
	DeliveryOrder  []string                   `json:"delivery_order"`
	WaitSessions   map[string]WaitSession     `json:"wait_sessions"`
	KeepaliveUsage map[string]map[string]int  `json:"keepalive_usage"`
	Tokens         map[string]TokenCredential `json:"tokens"`
	TaskDrafts     map[string]*TaskDraft      `json:"task_drafts,omitempty"`
	Approvals      map[string]*Approval       `json:"approvals,omitempty"`
	ApprovalOrder  []string                   `json:"approval_order,omitempty"`
	CalendarEvents map[string]*CalendarEvent  `json:"calendar_events,omitempty"`
	CalendarOrder  []string                   `json:"calendar_order,omitempty"`
	Rollout        map[string]*RolloutState   `json:"rollout,omitempty"`

	WarmKeepingEnabled   bool      `json:"warm_keeping_enabled"`
	WarmKeepingChangedAt time.Time `json:"warm_keeping_changed_at,omitempty"`
	WarmKeepingChangedBy string    `json:"warm_keeping_changed_by,omitempty"`
	WarmKeepingReason    string    `json:"warm_keeping_reason,omitempty"`

	NextSeq  int64              `json:"next_seq"`
	NextID   uint64             `json:"next_id"`
	Passkeys []persistedPasskey `json:"passkeys,omitempty"`
}

// stateFilePath returns the configured state file path. An explicit StateFile
// wins; otherwise it lives at <DataDir>/state.json. Empty means no persistence.
func (h *Hub) stateFilePath() string {
	if h.cfg.StateFile != "" {
		return h.cfg.StateFile
	}
	if h.cfg.DataDir == "" {
		return ""
	}
	return filepath.Join(h.cfg.DataDir, "state.json")
}

// auditFilePath returns the append-only audit log path. It follows DataDir, or
// the directory of an explicit StateFile when no DataDir is configured. Empty
// means audits are kept in memory only.
func (h *Hub) auditFilePath() string {
	if h.cfg.DataDir != "" {
		return filepath.Join(h.cfg.DataDir, "audit_events.jsonl")
	}
	if h.cfg.StateFile != "" {
		return filepath.Join(filepath.Dir(h.cfg.StateFile), "audit_events.jsonl")
	}
	return ""
}

func computeAuditHash(ev AuditEvent) string {
	payload := fmt.Sprintf("%s|%s|%s|%s|%s|%s|%s|%s",
		ev.PrevHash,
		ev.AuditID,
		ev.ActorType,
		ev.ActorID,
		ev.Action,
		ev.Target,
		ev.Detail,
		ev.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

// VerifyAuditChain checks the SHA-256 hash chain integrity of all recorded audit events.
func VerifyAuditChain(events []AuditEvent) error {
	prev := "GENESIS"
	for i, ev := range events {
		if ev.PrevHash != prev {
			return fmt.Errorf("audit event %d (%s): prev_hash mismatch: got %q want %q", i, ev.AuditID, ev.PrevHash, prev)
		}
		expected := computeAuditHash(ev)
		if ev.Hash != expected {
			return fmt.Errorf("audit event %d (%s): hash mismatch: got %q want %q", i, ev.AuditID, ev.Hash, expected)
		}
		prev = ev.Hash
	}
	return nil
}

func (h *Hub) appendAuditLocked(actorType, actorID, action, target, detail string, now time.Time) AuditEvent {
	prev := "GENESIS"
	if n := len(h.audits); n > 0 {
		prev = h.audits[n-1].Hash
	}
	ev := AuditEvent{
		AuditID:   h.nextUniqueID("aud"),
		ActorType: actorType,
		ActorID:   actorID,
		Action:    action,
		Target:    target,
		Detail:    detail,
		PrevHash:  prev,
		CreatedAt: now.UTC(),
	}
	ev.Hash = computeAuditHash(ev)
	h.audits = append(h.audits, ev)

	if p := h.auditFilePath(); p != "" {
		_ = h.appendAuditFileLocked(ev)
	}
	return ev
}

func (h *Hub) appendAuditFileLocked(ev AuditEvent) error {
	p := h.auditFilePath()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return err
}

func (h *Hub) saveStateLocked() error {
	target := h.stateFilePath()
	if target == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	toks := make(map[string]TokenCredential, len(h.tokens))
	for k, v := range h.tokens {
		toks[hex.EncodeToString(k[:])] = v
	}
	var pks []persistedPasskey
	for _, c := range h.webPasskeys {
		if c.PublicKey == nil {
			continue
		}
		pks = append(pks, persistedPasskey{
			CredentialID: base64.StdEncoding.EncodeToString(c.CredentialID),
			X:            base64.StdEncoding.EncodeToString(c.PublicKey.X.Bytes()),
			Y:            base64.StdEncoding.EncodeToString(c.PublicKey.Y.Bytes()),
			CreatedAt:    c.CreatedAt,
		})
	}
	st := persistedState{
		Agents:         h.agents,
		Threads:        h.threads,
		Messages:       h.messages,
		MessageOrder:   h.messageOrder,
		Deliveries:     h.deliveries,
		DeliveryOrder:  h.deliveryOrder,
		WaitSessions:   h.waitSessions,
		Passkeys:       pks,
		KeepaliveUsage: h.keepaliveUsage,
		Tokens:         toks,
		TaskDrafts:     h.taskDrafts,
		Approvals:      h.approvals,
		ApprovalOrder:  h.approvalOrder,
		CalendarEvents: h.calendarEvents,
		CalendarOrder:  h.calendarOrder,
		Rollout:        h.rollout,
		NextSeq:        h.nextSeq,
		NextID:         h.nextID,
	}
	st.WarmKeepingEnabled = h.warmKeepingEnabled
	st.WarmKeepingChangedAt = h.warmKeepingChangedAt
	st.WarmKeepingChangedBy = h.warmKeepingChangedBy
	st.WarmKeepingReason = h.warmKeepingReason
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func (h *Hub) loadFromDiskLocked() error {
	auditPath := h.auditFilePath()
	if auditPath != "" {
		if f, err := os.Open(auditPath); err == nil {
			defer f.Close()
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for sc.Scan() {
				line := sc.Bytes()
				if len(line) == 0 {
					continue
				}
				var ev AuditEvent
				if err := json.Unmarshal(line, &ev); err != nil {
					return fmt.Errorf("corrupt audit_events.jsonl: %w", err)
				}
				h.audits = append(h.audits, ev)
			}
			if err := sc.Err(); err != nil {
				return err
			}
			if err := VerifyAuditChain(h.audits); err != nil {
				return err
			}
		}
	}

	statePath := h.stateFilePath()
	if statePath == "" {
		return nil
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var st persistedState
	if err := json.Unmarshal(raw, &st); err != nil {
		return fmt.Errorf("corrupt state.json: %w", err)
	}
	if st.Agents != nil {
		h.agents = st.Agents
		// On restart, nobody holds an active long-poll socket yet.
		for _, ag := range h.agents {
			if ag.Presence == PresenceListening {
				ag.Presence = PresenceIdle
			}
		}
	}
	if st.Threads != nil {
		h.threads = st.Threads
	}
	if st.Messages != nil {
		h.messages = st.Messages
	}
	if st.MessageOrder != nil {
		h.messageOrder = st.MessageOrder
	}
	if st.Deliveries != nil {
		h.deliveries = st.Deliveries
	}
	if st.DeliveryOrder != nil {
		h.deliveryOrder = st.DeliveryOrder
	}
	if st.WaitSessions != nil {
		h.waitSessions = st.WaitSessions
	}
	if st.KeepaliveUsage != nil {
		h.keepaliveUsage = st.KeepaliveUsage
	}
	if st.TaskDrafts != nil {
		h.taskDrafts = st.TaskDrafts
	}
	if st.Approvals != nil {
		h.approvals = st.Approvals
	}
	if st.ApprovalOrder != nil {
		h.approvalOrder = st.ApprovalOrder
	}
	if st.CalendarEvents != nil {
		h.calendarEvents = st.CalendarEvents
	}
	if st.CalendarOrder != nil {
		h.calendarOrder = st.CalendarOrder
	}
	if st.Rollout != nil {
		h.rollout = st.Rollout
	}
	h.warmKeepingEnabled = st.WarmKeepingEnabled
	h.warmKeepingChangedAt = st.WarmKeepingChangedAt
	h.warmKeepingChangedBy = st.WarmKeepingChangedBy
	h.warmKeepingReason = st.WarmKeepingReason
	for kHex, cred := range st.Tokens {
		b, err := hex.DecodeString(kHex)
		if err == nil && len(b) == 32 {
			var arr [32]byte
			copy(arr[:], b)
			h.tokens[arr] = cred
		}
	}
	for _, pk := range st.Passkeys {
		credID, err1 := base64.StdEncoding.DecodeString(pk.CredentialID)
		xb, err2 := base64.StdEncoding.DecodeString(pk.X)
		yb, err3 := base64.StdEncoding.DecodeString(pk.Y)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		if h.webPasskeys == nil {
			h.webPasskeys = make(map[string]PasskeyCredential)
		}
		h.webPasskeys[string(credID)] = PasskeyCredential{
			CredentialID: credID,
			PublicKey: &ecdsa.PublicKey{
				Curve: elliptic.P256(),
				X:     new(big.Int).SetBytes(xb),
				Y:     new(big.Int).SetBytes(yb),
			},
			CreatedAt: pk.CreatedAt,
		}
	}
	if st.NextSeq > h.nextSeq {
		h.nextSeq = st.NextSeq
	}
	if st.NextID > h.nextID {
		h.nextID = st.NextID
	}
	return nil
}
