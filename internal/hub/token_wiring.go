package hub

import (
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
// SSE events 7 days. Audit events are kept (1 year, hash chain intact;
// pruning them would break chain verification, so they are only pruned
// by export-and-archive operations outside this readiness scope).
func (h *Hub) ApplyRetention(now time.Time) (messagesPruned, eventsPruned int) {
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
	if messagesPruned > 0 || eventsPruned > 0 {
		_ = h.saveStateLocked()
	}
	return messagesPruned, eventsPruned
}
