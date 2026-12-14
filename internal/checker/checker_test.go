package checker

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentops-v2-spike/internal/hub"
)

func writeSignedMockBinary(t *testing.T, dir, name, content, version string, priv ed25519.PrivateKey) (binPath, manPath string) {
	t.Helper()
	binPath = filepath.Join(dir, name)
	if err := os.WriteFile(binPath, []byte(content), 0o755); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	man, err := SignManifest(binPath, version, BinaryName, priv)
	if err != nil {
		t.Fatalf("SignManifest: %v", err)
	}
	manPath = binPath + ".manifest.json"
	b, _ := json.MarshalIndent(man, "", "  ")
	if err := os.WriteFile(manPath, b, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	return binPath, manPath
}

func TestManifestHashAndSignatureVerification_AndBinaryRollback(t *testing.T) {
	// Generate ephemeral signing keys in test memory ONLY (no keys in repo).
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)

	dir := t.TempDir()
	bin210, man210 := writeSignedMockBinary(t, dir, "checker-2.1.0", "binary-bytes-v2.1.0", "2.1.0", priv)
	bin212, man212 := writeSignedMockBinary(t, dir, "checker-2.1.2", "binary-bytes-v2.1.2", "2.1.2", priv)
	bin200, man200 := writeSignedMockBinary(t, dir, "checker-2.0.0", "binary-bytes-v2.0.0", "2.0.0", priv)

	// 1. Valid manifest + hash + semver passes.
	m, err := VerifyBinaryAndManifest(bin210, man210, "2.1.0", pub)
	if err != nil {
		t.Fatalf("expected valid verification for 2.1.0, got: %v", err)
	}
	if m.Version != "2.1.0" || len(m.SHA256) != 64 {
		t.Fatalf("unexpected manifest metadata: %+v", m)
	}

	// 2. Wrong public key rejected.
	if _, err := VerifyBinaryAndManifest(bin210, man210, "2.1.0", otherPub); !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("expected ErrSignatureInvalid with wrong pubkey, got: %v", err)
	}

	// 3. Version mismatch rejected.
	if _, err := VerifyBinaryAndManifest(bin210, man210, "2.1.2", pub); !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("expected ErrVersionMismatch, got: %v", err)
	}

	// 4. Tampered binary rejected (SHA-256 mismatch).
	tamperedBin := filepath.Join(dir, "checker-tampered")
	_ = os.WriteFile(tamperedBin, []byte("evil-modified-bytes"), 0o755)
	if _, err := VerifyBinaryAndManifest(tamperedBin, man210, "2.1.0", pub); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("expected ErrHashMismatch on tampered binary, got: %v", err)
	}

	// 5. End-to-end binary rollback proof with Hub:
	//    - 2.0.0 (validly signed, but < hub min 2.1.0) -> rejected 403 HUB_CHECKER_VERSION.
	//    - 2.1.2 -> accepted; rollback VM active binary to 2.1.0 -> passes manifest verify and Hub accepts 200 OK with same token & path_mode.
	h, err := hub.NewHub(hub.TestConfig(t.TempDir()))
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPilot4Agents(hub.ModeWait)
	h.RegisterToken("tok-chk-pixel", hub.ScopeHubWait, "pixel")
	srv := httptest.NewServer(h)
	defer srv.Close()

	// Old 2.0.0 rejected by Hub.
	m200, err := VerifyBinaryAndManifest(bin200, man200, "2.0.0", pub)
	if err != nil {
		t.Fatalf("2.0.0 manifest verify failed: %v", err)
	}
	cfgOld := DefaultConfig()
	cfgOld.HubURL = srv.URL
	cfgOld.AgentID = "pixel"
	cfgOld.Token = "tok-chk-pixel"
	cfgOld.Version = m200.Version
	cfgOld.BinaryHash = m200.SHA256
	cfgOld.WaitTimeout = 50 * time.Millisecond
	cfgOld.ReconnectJitterMax = 0
	cliOld, err := NewClient(cfgOld)
	if err != nil {
		t.Fatalf("NewClient old: %v", err)
	}
	errOld := cliOld.Run(context.Background())
	if !errors.Is(errOld, ErrVersionRejected) {
		t.Fatalf("expected ErrVersionRejected for 2.0.0, got: %v", errOld)
	}

	// Verify 2.1.2 works, then simulate rollback to 2.1.0 with same token and path_mode.
	m212, err := VerifyBinaryAndManifest(bin212, man212, "2.1.2", pub)
	if err != nil {
		t.Fatalf("verify 2.1.2: %v", err)
	}
	for _, man := range []Manifest{m212, m} {
		cfg := DefaultConfig()
		cfg.HubURL = srv.URL
		cfg.AgentID = "pixel"
		cfg.Token = "tok-chk-pixel"
		cfg.Version = man.Version
		cfg.BinaryHash = man.SHA256
		cfg.WaitTimeout = 40 * time.Millisecond
		cfg.ReconnectJitterMax = 0

		cli, err := NewClient(cfg)
		if err != nil {
			t.Fatalf("NewClient %s: %v", man.Version, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Millisecond)
		err = cli.Run(ctx)
		cancel()
		if err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			t.Fatalf("checker %s failed unexpectedly: %v", man.Version, err)
		}
	}
	if h.Snapshot().AgentPathModes["pixel"] != hub.ModeWait {
		t.Fatalf("binary rollback unexpectedly altered path_mode")
	}
}

func TestTokenFilePermissionsAndRedaction(t *testing.T) {
	dir := t.TempDir()
	insecurePath := filepath.Join(dir, "tok-insecure")
	_ = os.WriteFile(insecurePath, []byte("secret-tok\n"), 0o644)
	if _, err := LoadTokenFile(insecurePath); err == nil {
		t.Fatalf("expected LoadTokenFile to reject 0644 file")
	}

	securePath := filepath.Join(dir, "tok-0600")
	_ = os.WriteFile(securePath, []byte("secret-tok\n"), 0o600)
	tok, err := LoadTokenFile(securePath)
	if err != nil || tok != "secret-tok" {
		t.Fatalf("LoadTokenFile 0600 failed: tok=%q err=%v", tok, err)
	}

	cfg := DefaultConfig()
	cfg.Token = "super-secret-value-123"
	if s := cfg.String(); s == "" || contains(s, "super-secret-value-123") {
		t.Fatalf("Config.String leaked token: %s", s)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexStr(s, sub) >= 0)
}

func indexStr(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestCheckerClient_ReconnectBackoffJitter_NoFalseWake_NoDuplicates(t *testing.T) {
	t.Run("ZeroFalseWakeOnTimeoutAndShadow", func(t *testing.T) {
		h, err := hub.NewHub(hub.TestConfig(t.TempDir()))
		if err != nil {
			t.Fatalf("NewHub: %v", err)
		}
		h.RegisterPilot4Agents(hub.ModeWait)
		h.RegisterToken("tok-chk-pixel", hub.ScopeHubWait, "pixel")
		h.RegisterToken("tok-gw-send", hub.ScopeGatewayCaptainSend, "indra")
		h.RegisterToken("tok-admin", hub.ScopeAdmin, "admin")
		srv := httptest.NewServer(h)
		defer srv.Close()

		var woke atomic.Int64
		var timeouts atomic.Int64
		cfg := DefaultConfig()
		cfg.HubURL = srv.URL
		cfg.AgentID = "pixel"
		cfg.Token = "tok-chk-pixel"
		cfg.Version = "2.1.0"
		cfg.WaitTimeout = 25 * time.Millisecond
		cfg.HeartbeatInterval = 30 * time.Millisecond
		cfg.ReconnectJitterMax = 5 * time.Millisecond
		cfg.WakeHandler = func(ctx context.Context, item hub.WaitItem) error {
			woke.Add(1)
			return nil
		}
		cfg.OnEvent = func(ev ClientEvent) {
			if ev.Kind == EventTimeout {
				timeouts.Add(1)
			}
		}
		cli, err := NewClient(cfg)
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		_ = cli.Run(ctx)
		cancel()

		if timeouts.Load() < 2 {
			t.Fatalf("expected >= 2 clean timeout reconnects, got %d", timeouts.Load())
		}
		if woke.Load() != 0 {
			t.Fatalf("expected 0 false wakeups on timeout+heartbeat, got %d", woke.Load())
		}
	})

	t.Run("BackoffRetryAfterAndIdempotentDedup", func(t *testing.T) {
		var reqNum atomic.Int64
		var wakesMu sync.Mutex
		var woken []hub.WaitItem
		var dedups atomic.Int64
		var sawRetryAfter atomic.Int64
		var sawBackoff atomic.Int64

		lease1 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		lease2 := lease1.Add(5 * time.Minute)

		mockHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v2/hub/heartbeat" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true,"data":{"status":"ok"}}`))
				return
			}
			n := reqNum.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch n {
			case 1:
				// 503 with Retry-After
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"HUB_WAIT_CAPACITY","message":"busy"}}`))
			case 2:
				// 500 -> exponential backoff
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"HUB_ERR","message":"boom"}}`))
			case 3, 4:
				// Duplicate (dlv_1, lease1) sent twice across reconnect!
				resp := hub.APIResponse{
					OK: true,
					Data: hub.WaitResponseData{
						Items: []hub.WaitItem{{
							DeliveryID:     "dlv_1",
							MessageID:      "msg_1",
							ThreadID:       "thr_1",
							Kind:           "chat_captain",
							LeaseExpiresAt: lease1,
						}},
						WakeAgent: true,
					},
				}
				_ = json.NewEncoder(w).Encode(resp)
			case 5:
				// New lease for same delivery_id SHOULD wake again.
				resp := hub.APIResponse{
					OK: true,
					Data: hub.WaitResponseData{
						Items: []hub.WaitItem{{
							DeliveryID:     "dlv_1",
							MessageID:      "msg_1",
							ThreadID:       "thr_1",
							Kind:           "chat_captain",
							LeaseExpiresAt: lease2,
						}},
						WakeAgent: true,
					},
				}
				_ = json.NewEncoder(w).Encode(resp)
			default:
				// Stop test cleanly via 401
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"HUB_UNAUTHENTICATED","message":"done"}}`))
			}
		}))
		defer mockHub.Close()

		cfg := DefaultConfig()
		cfg.HubURL = mockHub.URL
		cfg.AgentID = "pixel"
		cfg.Token = "tok-chk-pixel"
		cfg.Version = "2.1.0"
		cfg.WaitTimeout = 50 * time.Millisecond
		cfg.ReconnectJitterMax = 2 * time.Millisecond
		cfg.BackoffSteps = []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}
		cfg.WakeHandler = func(ctx context.Context, item hub.WaitItem) error {
			wakesMu.Lock()
			woken = append(woken, item)
			wakesMu.Unlock()
			return nil
		}
		cfg.OnEvent = func(ev ClientEvent) {
			switch ev.Kind {
			case EventWakeDeduplicated:
				dedups.Add(1)
			case EventRetryAfter:
				sawRetryAfter.Add(1)
			case EventBackoff:
				sawBackoff.Add(1)
			}
		}

		cli, err := NewClient(cfg)
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = cli.Run(ctx)
		if !errors.Is(err, ErrFatalAuth) {
			t.Fatalf("expected ErrFatalAuth at end of mock sequence, got: %v", err)
		}

		wakesMu.Lock()
		nWoken := len(woken)
		wakesMu.Unlock()
		if nWoken != 2 {
			t.Fatalf("expected 2 unique lease wakes (dlv_1@lease1 once + dlv_1@lease2 once), got %d", nWoken)
		}
		if dedups.Load() != 1 {
			t.Fatalf("expected 1 deduplicated event, got %d", dedups.Load())
		}
		if sawRetryAfter.Load() != 1 || sawBackoff.Load() != 1 {
			t.Fatalf("expected 1 retry_after and 1 backoff, got retry=%d backoff=%d", sawRetryAfter.Load(), sawBackoff.Load())
		}
	})
}

func TestCheckerClient_ShadowModeAndRollbackPoll(t *testing.T) {
	h, err := hub.NewHub(hub.TestConfig(t.TempDir()))
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPilot4Agents(hub.ModeShadow)
	h.RegisterToken("tok-chk-pixel", hub.ScopeHubWait, "pixel")
	h.RegisterToken("tok-gw-send", hub.ScopeGatewayCaptainSend, "indra")
	h.RegisterToken("tok-admin", hub.ScopeAdmin, "admin")
	srv := httptest.NewServer(h)
	defer srv.Close()

	var woke atomic.Int64
	var shadows atomic.Int64
	var modePoll atomic.Int64

	cfg := DefaultConfig()
	cfg.HubURL = srv.URL
	cfg.AgentID = "pixel"
	cfg.Token = "tok-chk-pixel"
	cfg.Version = "2.1.0"
	cfg.WaitTimeout = 40 * time.Millisecond
	cfg.ReconnectJitterMax = 2 * time.Millisecond
	cfg.BackoffSteps = []time.Duration{5 * time.Millisecond}
	cfg.StopOnModePoll = true
	cfg.WakeHandler = func(ctx context.Context, item hub.WaitItem) error {
		woke.Add(1)
		return nil
	}
	cfg.OnEvent = func(ev ClientEvent) {
		switch ev.Kind {
		case EventShadowObserved:
			shadows.Add(1)
		case EventModePoll:
			modePoll.Add(1)
		}
	}

	cli, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- cli.Run(ctx)
	}()

	// Wait until pixel shadow waiter is active, then send message to pixel.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && !h.HasActiveWaiter("pixel") {
		time.Sleep(time.Millisecond)
	}

	reqBody, _ := json.Marshal(map[string]interface{}{
		"thread_id": "thr_sh",
		"kind":      "chat_captain",
		"body":      "shadow test @pixel",
		"mentions":  []string{"pixel"},
	})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/hub/messages", bytes.NewReader(reqBody))
	req.Header.Set("Authorization", "Bearer tok-gw-send")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "sh-cli-1")
	resp, err := (&http.Client{}).Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("send message failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	// Wait for shadow observation.
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) && shadows.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if shadows.Load() == 0 || woke.Load() != 0 {
		t.Fatalf("expected shadow observation with 0 wakes, got shadows=%d woke=%d", shadows.Load(), woke.Load())
	}

	// Switch pixel to poll -> checker receives HUB_MODE_POLL and stops cleanly.
	pmBody, _ := json.Marshal(map[string]string{"mode": "poll", "reason": "rollback test"})
	pmReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/path-mode", bytes.NewReader(pmBody))
	pmReq.Header.Set("Authorization", "Bearer tok-admin")
	pmReq.Header.Set("Content-Type", "application/json")
	pmResp, err := (&http.Client{}).Do(pmReq)
	if err != nil || pmResp.StatusCode != http.StatusOK {
		t.Fatalf("switch path-mode to poll failed: err=%v resp=%v", err, pmResp)
	}
	pmResp.Body.Close()

	runErr := <-done
	if !errors.Is(runErr, ErrModePoll) || modePoll.Load() == 0 {
		t.Fatalf("expected ErrModePoll on rollback to poll, got err=%v events=%d", runErr, modePoll.Load())
	}
}
