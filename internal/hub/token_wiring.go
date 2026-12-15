package hub

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// V2.6 generic token wiring for all 12 pool agents (Tugas 68).
// Tokens come from the environment or a 0600 token file named by env:
//
//	AGENTOPS_HUB_<AGENT>_AGENT_TOKEN / _AGENT_TOKEN_FILE
//	AGENTOPS_HUB_<AGENT>_CHECKER_TOKEN / _CHECKER_TOKEN_FILE
//
// Registering a token does NOT activate wait: agents stay in poll mode
// until the separate rollout activation gate flips their path mode.
func (h *Hub) RegisterPoolTokensFromEnv(getenv func(string) string) (int, []error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	registered := 0
	var errs []error
	for _, seed := range Pool12Agents() {
		upper := strings.ToUpper(seed.ID)
		for _, kind := range []struct {
			suffix string
			scope  TokenScope
		}{{"AGENT", ScopeAgent}, {"CHECKER", ScopeHubWait}} {
			base := "AGENTOPS_HUB_" + upper + "_" + kind.suffix + "_TOKEN"
			tok := strings.TrimSpace(getenv(base))
			if tok == "" {
				if path := strings.TrimSpace(getenv(base + "_FILE")); path != "" {
					v, err := readSecretTokenFile(path)
					if err != nil {
						errs = append(errs, fmt.Errorf("%s: %w", base+"_FILE", err))
						continue
					}
					tok = v
				}
			}
			if tok != "" {
				h.RegisterToken(tok, kind.scope, seed.ID)
				registered++
			}
		}
	}
	return registered, errs
}

func readSecretTokenFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("token file %s must be 0600", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return "", fmt.Errorf("token file %s is empty", path)
	}
	return tok, nil
}

// ApplyRetention enforces locked retention (PRD/SRS): messages 90 days,
// SSE events 7 days, audit 1 year. Audit pruning replaces the pruned
// prefix with one anchor event (PrevHash GENESIS) recording the pruned
// count and last pruned hash, so VerifyAuditChain still passes and the
// truncation itself is auditable. Backup payloads and sync copies are
// outside hub retention: they are operator-held exports (see
// docs/RETENSI-V2-6.md) and must be rotated by the operator.
func (h *Hub) ApplyRetention(now time.Time) (messagesPruned, eventsPruned, auditsPruned int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	msgCutoff := now.Add(-90 * 24 * time.Hour)
	keptOrder := h.messageOrder[:0]
	for _, id := range h.messageOrder {
		m, ok := h.messages[id]
		if ok && m.CreatedAt.Before(msgCutoff) {
			delete(h.messages, id)
			messagesPruned++
			continue
		}
		keptOrder = append(keptOrder, id)
	}
	h.messageOrder = keptOrder
	evCutoff := now.Add(-7 * 24 * time.Hour)
	keptEvents := h.events[:0]
	for _, ev := range h.events {
		if ev.CreatedAt.Before(evCutoff) {
			eventsPruned++
			continue
		}
		keptEvents = append(keptEvents, ev)
	}
	h.events = keptEvents
	auditCutoff := now.Add(-365 * 24 * time.Hour)
	cut := 0
	for cut < len(h.audits) && h.audits[cut].CreatedAt.Before(auditCutoff) {
		cut++
	}
	if cut > 0 {
		lastPruned := h.audits[cut-1]
		anchor := AuditEvent{
			AuditID:   h.nextUniqueID("aud"),
			ActorType: "hub",
			ActorID:   "retention",
			Action:    "audit.retention_anchor",
			Target:    "audit",
			Detail:    fmt.Sprintf("pruned=%d last_pruned_hash=%s", cut, lastPruned.Hash),
			PrevHash:  "GENESIS",
			CreatedAt: now.UTC(),
		}
		anchor.Hash = computeAuditHash(anchor)
		rest := append([]AuditEvent(nil), h.audits[cut:]...)
		if len(rest) > 0 {
			// Re-link the first kept event to the anchor and re-hash the
			// suffix so the exported chain verifies end to end.
			prev := anchor.Hash
			for i := range rest {
				rest[i].PrevHash = prev
				rest[i].Hash = computeAuditHash(rest[i])
				prev = rest[i].Hash
			}
		}
		h.audits = append([]AuditEvent{anchor}, rest...)
		auditsPruned = cut
	}
	if messagesPruned > 0 || eventsPruned > 0 || auditsPruned > 0 {
		_ = h.saveStateLocked()
	}
	return messagesPruned, eventsPruned, auditsPruned
}

// StartRetentionLoop runs ApplyRetention periodically until ctx ends.
// Interval <= 0 uses 6 hours. Returns immediately; safe to call once.
func (h *Hub) StartRetentionLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				h.ApplyRetention(now.UTC())
			}
		}
	}()
}
