package hub

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestV26_PoolTokenWiringEnvAndFile(t *testing.T) {
	cfg := TestConfig(t.TempDir())
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.RegisterPool12Agents(ModePoll)
	dir := t.TempDir()
	good := filepath.Join(dir, "astra-agent.txt")
	if err := os.WriteFile(good, []byte("tok-astra-agent\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "lyra-agent.txt")
	if err := os.WriteFile(bad, []byte("tok-lyra-agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"AGENTOPS_HUB_ASTRA_AGENT_TOKEN_FILE": good,
		"AGENTOPS_HUB_ASTRA_CHECKER_TOKEN":    "tok-astra-checker",
		"AGENTOPS_HUB_LYRA_AGENT_TOKEN_FILE":  bad,
		"AGENTOPS_HUB_ZETA_CHECKER_TOKEN":     "tok-zeta-checker",
		"AGENTOPS_HUB_RAVEN_AGENT_TOKEN":      "tok-raven-agent",
	}
	n, errs := h.RegisterPoolTokensFromEnv(func(k string) string { return env[k] })
	if n != 4 {
		t.Errorf("registered=%d want 4", n)
	}
	if len(errs) != 1 {
		t.Errorf("errs=%v want 1 (0644 file rejected)", errs)
	}
	// Wiring must not activate wait: every agent stays poll/offline.
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.agents) != 12 {
		t.Errorf("agents=%d want 12", len(h.agents))
	}
	for id, a := range h.agents {
		if a.PathMode != ModePoll || a.Presence != PresenceOffline {
			t.Errorf("agent %s activated by wiring: mode=%s presence=%s", id, a.PathMode, a.Presence)
		}
	}
}

func TestV26_RetentionPrunesOldMessagesAndEvents(t *testing.T) {
	cfg := TestConfig(t.TempDir())
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	h.mu.Lock()
	h.messages["old"] = Message{ID: "old", CreatedAt: now.Add(-100 * 24 * time.Hour)}
	h.messages["new"] = Message{ID: "new", CreatedAt: now}
	h.messageOrder = []string{"old", "new"}
	h.events = []Event{{Seq: 1, CreatedAt: now.Add(-8 * 24 * time.Hour)}, {Seq: 2, CreatedAt: now}}
	h.mu.Unlock()
	mp, ep, _ := h.ApplyRetention(now)
	if mp != 1 || ep != 1 {
		t.Fatalf("pruned messages=%d events=%d want 1/1", mp, ep)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.messages["new"]; !ok || len(h.events) != 1 {
		t.Errorf("retention kept wrong records")
	}
}
