package hub

import (
	"context"
	"testing"
	"time"
)

func TestV26_RetentionAuditAnchorKeepsChain(t *testing.T) {
	cfg := TestConfig(t.TempDir())
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	h.mu.Lock()
	h.appendAuditLocked("web", "indra", "uji.lama", "x", "lama", now.Add(-400*24*time.Hour))
	h.appendAuditLocked("web", "indra", "uji.baru", "x", "baru", now)
	h.mu.Unlock()
	_, _, ap := h.ApplyRetention(now)
	if ap != 1 {
		t.Fatalf("audits pruned=%d want 1", ap)
	}
	h.mu.Lock()
	events := append([]AuditEvent(nil), h.audits...)
	h.mu.Unlock()
	if err := VerifyAuditChain(events); err != nil {
		t.Fatalf("chain broken after audit retention: %v", err)
	}
	if events[0].Action != "audit.retention_anchor" {
		t.Errorf("first event = %s want anchor", events[0].Action)
	}
}

func TestV26_RetentionLoopRunsPeriodically(t *testing.T) {
	cfg := TestConfig(t.TempDir())
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	h.mu.Lock()
	h.messages["old"] = Message{ID: "old", CreatedAt: now.Add(-100 * 24 * time.Hour)}
	h.messageOrder = []string{"old"}
	h.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.StartRetentionLoop(ctx, 10*time.Millisecond)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		_, ok := h.messages["old"]
		h.mu.Unlock()
		if !ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("periodic retention did not prune old message")
}
