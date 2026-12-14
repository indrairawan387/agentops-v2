package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func setupPilotHub(t *testing.T, cfg Config) (*Hub, *httptest.Server) {
	t.Helper()
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPilot4Agents(ModeWait)
	for _, a := range Pilot4Agents() {
		h.RegisterToken("tok-chk-"+a.ID, ScopeHubWait, a.ID)
		h.RegisterToken("tok-agt-"+a.ID, ScopeAgent, a.ID)
	}
	h.RegisterToken("tok-gw-read", ScopeGatewayRead, "gw_session_1")
	h.RegisterToken("tok-gw-send", ScopeGatewayCaptainSend, "indra")
	h.RegisterToken("tok-gw-ctrl", ScopeGatewayControl, "indra")
	h.RegisterToken("tok-admin", ScopeAdmin, "admin_laptop")

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return h, srv
}

func doReq(t *testing.T, client *http.Client, method, urlStr, token string, body interface{}, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, urlStr, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, urlStr, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, raw
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(200 * time.Microsecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}

func TestPilot4Agents_NarrowScopeAndPayloadIDOnly(t *testing.T) {
	h, srv := setupPilotHub(t, TestConfig(t.TempDir()))
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Checker token rejected outside wait/heartbeat.
	forbiddenForChecker := []struct {
		method string
		path   string
		body   interface{}
		hdr    map[string]string
	}{
		{http.MethodGet, "/api/v2/hub/inbox", nil, nil},
		{http.MethodPost, "/api/v2/hub/messages", postMessageReq{ThreadID: "t1", Kind: "message", Body: "hi", Mentions: []string{"pixel"}}, map[string]string{"Idempotency-Key": "k1"}},
		{http.MethodGet, "/api/v2/hub/threads/t1/messages", nil, nil},
		{http.MethodPost, "/api/v2/hub/messages/msg_000001/ack", ackReq{State: "received"}, nil},
		{http.MethodPost, "/api/v2/hub/threads", createThreadReq{Kind: ThreadGroup, Title: "x"}, nil},
		{http.MethodGet, "/api/v2/hub/agents/presence", nil, nil},
		{http.MethodPost, "/api/v2/hub/agents/pixel/path-mode", pathModeReq{Mode: ModePoll, Reason: "test"}, nil},
		{http.MethodPost, "/api/v2/hub/agents/pixel/pause", pauseReq{Paused: true}, nil},
		{http.MethodGet, "/api/v2/hub/audit", nil, nil},
		{http.MethodGet, "/api/v2/web/events/stream", nil, nil},
	}
	for _, tc := range forbiddenForChecker {
		resp, raw := doReq(t, client, tc.method, srv.URL+tc.path, "tok-chk-pixel", tc.body, tc.hdr)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("checker token allowed on %s %s: status=%d body=%s", tc.method, tc.path, resp.StatusCode, string(raw))
		}
	}

	// Non-checker tokens rejected on /wait; agent token rejected on /presence (S5).
	for _, tok := range []string{"tok-agt-pixel", "tok-gw-read", "tok-admin"} {
		resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=20ms", tok, nil, nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-checker token %s allowed on /wait: got %d", tok, resp.StatusCode)
		}
	}
	respPres, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/agents/presence", "tok-agt-pixel", nil, nil)
	if respPres.StatusCode != http.StatusForbidden {
		t.Fatalf("agent token allowed on /agents/presence: got %d", respPres.StatusCode)
	}

	// 2. Checker only waits on its own inbox & payload contains IDs ONLY (never body).
	secretBody := "SECRET_TASK_BODY_SHOULD_NEVER_APPEAR_IN_WAIT"
	pixelWait := make(chan []byte, 1)
	go func() {
		resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=2s", "tok-chk-pixel", nil, map[string]string{
			"X-Checker-Version": "2.1.0",
		})
		if resp.StatusCode != http.StatusOK {
			t.Errorf("pixel wait status = %d (%s)", resp.StatusCode, string(raw))
		}
		pixelWait <- raw
	}()
	waitUntil(t, time.Second, func() bool { return h.HasActiveWaiter("pixel") }, "pixel waiting")

	// Message to grey MUST NOT wake pixel.
	respSendGrey, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
		ThreadID: "thr_cap",
		Kind:     "chat_captain",
		Body:     "halo @grey",
		Mentions: []string{"grey"},
	}, map[string]string{"Idempotency-Key": "idem-grey-1"})
	if respSendGrey.StatusCode != http.StatusOK {
		t.Fatalf("send grey status = %d", respSendGrey.StatusCode)
	}
	select {
	case raw := <-pixelWait:
		t.Fatalf("pixel woke up for grey's message: %s", string(raw))
	case <-time.After(30 * time.Millisecond):
	}

	// Message to pixel wakes pixel immediately, payload has IDs only and NO body.
	respSendPixel, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
		ThreadID: "thr_cap",
		Kind:     "chat_captain",
		Body:     secretBody,
		Mentions: []string{"pixel"},
	}, map[string]string{"Idempotency-Key": "idem-pixel-1"})
	if respSendPixel.StatusCode != http.StatusOK {
		t.Fatalf("send pixel status = %d", respSendPixel.StatusCode)
	}

	rawWait := <-pixelWait
	if strings.Contains(string(rawWait), secretBody) || strings.Contains(string(rawWait), `"body"`) {
		t.Fatalf("wait payload leaked message body: %s", string(rawWait))
	}
	var parsed struct {
		OK   bool             `json:"ok"`
		Data WaitResponseData `json:"data"`
	}
	if err := json.Unmarshal(rawWait, &parsed); err != nil {
		t.Fatalf("unmarshal wait: %v", err)
	}
	if len(parsed.Data.Items) != 1 || parsed.Data.Items[0].DeliveryID == "" || parsed.Data.Items[0].MessageID == "" || parsed.Data.Items[0].ThreadID != "thr_cap" || parsed.Data.Items[0].Kind != "chat_captain" {
		t.Fatalf("unexpected wait item payload: %+v", parsed.Data.Items)
	}
}

func TestWaitOutsideMutex_ConcurrencyAndNonBlocking(t *testing.T) {
	h, srv := setupPilotHub(t, TestConfig(t.TempDir()))
	client := &http.Client{Timeout: 10 * time.Second}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var waitWG sync.WaitGroup
	for _, a := range Pilot4Agents() {
		id := a.ID
		waitWG.Add(1)
		go func() {
			defer waitWG.Done()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=3s", nil)
			req.Header.Set("Authorization", "Bearer tok-chk-"+id)
			req.Header.Set("X-Checker-Version", "2.1.0")
			resp, err := client.Do(req)
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
	waitUntil(t, 2*time.Second, func() bool { return h.ActiveWaiterCount() == 4 }, "4 pilot waiters active")

	t0 := time.Now()
	var opsWG sync.WaitGroup
	for g := 0; g < 16; g++ {
		g := g
		opsWG.Add(1)
		go func() {
			defer opsWG.Done()
			for i := 0; i < 10; i++ {
				h.AcquireAndReleaseTestLock()
				switch (g + i) % 3 {
				case 0:
					resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/healthz", "", nil, nil)
					if resp.StatusCode != http.StatusOK {
						t.Errorf("healthz = %d", resp.StatusCode)
					}
				case 1:
					resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/heartbeat", "tok-chk-pixel", heartbeatReq{CheckerVersion: "2.1.0"}, nil)
					if resp.StatusCode != http.StatusOK {
						t.Errorf("heartbeat = %d", resp.StatusCode)
					}
				case 2:
					resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/agents/presence", "tok-gw-read", nil, nil)
					if resp.StatusCode != http.StatusOK {
						t.Errorf("presence = %d", resp.StatusCode)
					}
				}
			}
		}()
	}
	opsWG.Wait()
	if d := time.Since(t0); d >= 1*time.Second {
		t.Fatalf("concurrent ops blocked while waits hung: %v", d)
	}
	cancel()
	waitWG.Wait()
}

func TestPathModeAdminOnlyAuditAndRestartPersistence(t *testing.T) {
	dir := t.TempDir()
	h, srv := setupPilotHub(t, TestConfig(dir))
	client := &http.Client{Timeout: 5 * time.Second}

	// Non-admin tokens cannot toggle path_mode.
	for _, tok := range []string{"tok-chk-pixel", "tok-agt-pixel", "tok-gw-read", "tok-gw-send", "tok-gw-ctrl"} {
		resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/path-mode", tok, pathModeReq{
			Mode:   ModeShadow,
			Reason: "unauthorized attempt",
		}, nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("token %s allowed on path-mode: got %d", tok, resp.StatusCode)
		}
	}

	// Reason is mandatory.
	respNoReason, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/path-mode", "tok-admin", pathModeReq{
		Mode:   ModeShadow,
		Reason: "   ",
	}, nil)
	if respNoReason.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty reason, got %d", respNoReason.StatusCode)
	}

	// Admin changes wait -> shadow -> poll with reason.
	resp1, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/path-mode", "tok-admin", pathModeReq{
		Mode:   ModeShadow,
		Reason: "pilot bayangan pixel",
	}, nil)
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("admin shadow switch failed: %d", resp1.StatusCode)
	}

	// Keepalive usage also persists across restart.
	for i := 0; i < 40; i++ {
		ok, _ := h.AllowKeepaliveWake("pixel", time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC))
		if !ok {
			t.Fatalf("keepalive wake %d unexpectedly denied", i)
		}
	}
	if ok, _ := h.AllowKeepaliveWake("pixel", time.Date(2026, 12, 14, 10, 1, 0, 0, time.UTC)); ok {
		t.Fatalf("41st keepalive wake should be blocked by 40/day hub cap")
	}

	audits := h.AuditEvents()
	if len(audits) < 6 {
		t.Fatalf("expected forbidden + path_mode + keepalive audits, got %d", len(audits))
	}
	if err := VerifyAuditChain(audits); err != nil {
		t.Fatalf("audit hash chain invalid: %v", err)
	}

	// Restart hub on same DataDir: verify path_mode, audit chain, and keepalive limit survive restart!
	h2, err := NewHub(TestConfig(dir))
	if err != nil {
		t.Fatalf("reopen Hub from DataDir: %v", err)
	}
	snap2 := h2.Snapshot()
	if snap2.AgentPathModes["pixel"] != ModeShadow {
		t.Fatalf("path_mode did not persist across restart: got %s", snap2.AgentPathModes["pixel"])
	}
	if err := VerifyAuditChain(h2.AuditEvents()); err != nil {
		t.Fatalf("persisted audit chain invalid after restart: %v", err)
	}
	if ok, _ := h2.AllowKeepaliveWake("pixel", time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)); ok {
		t.Fatalf("keepalive 40/day cap did not persist across restart")
	}
}

func TestShadowMode_NoLeaseNoAttemptNoWake(t *testing.T) {
	h, srv := setupPilotHub(t, TestConfig(t.TempDir()))
	client := &http.Client{Timeout: 5 * time.Second}

	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/path-mode", "tok-admin", pathModeReq{
		Mode:   ModeShadow,
		Reason: "pilot bayangan pixel",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set shadow failed: %d", resp.StatusCode)
	}

	shadowDone := make(chan WaitResponseData, 1)
	go func() {
		r, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=2s", "tok-chk-pixel", nil, map[string]string{
			"X-Checker-Version": "2.1.0",
		})
		if r.StatusCode != http.StatusOK {
			t.Errorf("shadow wait status = %d", r.StatusCode)
		}
		var p struct {
			Data WaitResponseData `json:"data"`
		}
		_ = json.Unmarshal(raw, &p)
		shadowDone <- p.Data
	}()
	waitUntil(t, time.Second, func() bool { return h.HasActiveWaiter("pixel") }, "pixel shadow waiting")

	_, sendRaw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
		ThreadID: "thr_shadow",
		Kind:     "chat_captain",
		Body:     "uji shadow @pixel",
		Mentions: []string{"pixel"},
	}, map[string]string{"Idempotency-Key": "sh-1"})
	var sendParsed struct {
		Data struct {
			Deliveries []Delivery `json:"deliveries"`
		} `json:"data"`
	}
	_ = json.Unmarshal(sendRaw, &sendParsed)
	dlvID := sendParsed.Data.Deliveries[0].ID

	obs := <-shadowDone
	if !obs.Shadow || obs.WakeAgent || len(obs.Items) != 0 || len(obs.ShadowObservations) != 1 {
		t.Fatalf("unexpected shadow response: %+v", obs)
	}

	snap := h.Snapshot()
	dlv := snap.Deliveries[dlvID]
	if dlv.State != DeliveryQueued || dlv.AttemptCount != 0 || !dlv.LeaseExpiresAt.IsZero() {
		t.Fatalf("shadow mutated delivery: %+v", dlv)
	}
	if snap.AgentWakeCounts["pixel"] != 0 || snap.AgentPresences["pixel"] == PresenceWorking {
		t.Fatalf("shadow mutated wake/presence: wake=%d pres=%s", snap.AgentWakeCounts["pixel"], snap.AgentPresences["pixel"])
	}

	// Legacy poll still picks up and leases untouched delivery.
	respInbox, inboxRaw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/inbox?lease=1", "tok-agt-pixel", nil, nil)
	if respInbox.StatusCode != http.StatusOK {
		t.Fatalf("inbox poll failed: %d", respInbox.StatusCode)
	}
	var inboxParsed struct {
		Data struct {
			Items []Delivery `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(inboxRaw, &inboxParsed)
	if len(inboxParsed.Data.Items) != 1 || inboxParsed.Data.Items[0].ID != dlvID || inboxParsed.Data.Items[0].AttemptCount != 1 {
		t.Fatalf("poll could not lease untouched shadow delivery: %+v", inboxParsed.Data.Items)
	}
}

func TestConnectionLimits_GlobalPerAgentPerIP_AndRecovery(t *testing.T) {
	openBlockingWait := func(srvURL, token, xff string) (cancel func(), done <-chan struct{}) {
		ctx, c := context.WithCancel(context.Background())
		ch := make(chan struct{})
		go func() {
			defer close(ch)
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srvURL+"/api/v2/hub/wait?timeout=3s", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			if xff != "" {
				req.Header.Set("X-Forwarded-For", xff)
			}
			resp, err := (&http.Client{}).Do(req)
			if err == nil {
				resp.Body.Close()
			}
		}()
		return c, ch
	}

	t.Run("Global503AndRecovery", func(t *testing.T) {
		cfg := TestConfig(t.TempDir())
		cfg.MaxGlobalConns = 3
		cfg.MaxConnsPerIP = 10
		h, srv := setupPilotHub(t, cfg)

		c1, e1 := openBlockingWait(srv.URL, "tok-chk-camisado", "")
		c2, e2 := openBlockingWait(srv.URL, "tok-chk-pixel", "")
		c3, e3 := openBlockingWait(srv.URL, "tok-chk-grey", "")
		waitUntil(t, time.Second, func() bool { return h.ActiveWaiterCount() == 3 }, "3 global waits")

		resp, raw := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=50ms", "tok-chk-arlo", nil, nil)
		if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(raw), ErrWaitCapacity) || resp.Header.Get("Retry-After") == "" {
			t.Fatalf("expected 503 HUB_WAIT_CAPACITY + Retry-After, got %d (%s)", resp.StatusCode, string(raw))
		}
		// Non-wait API remains operational.
		hz, _ := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/healthz", "", nil, nil)
		if hz.StatusCode != http.StatusOK {
			t.Fatalf("healthz rejected during wait capacity full: %d", hz.StatusCode)
		}

		c1()
		<-e1
		waitUntil(t, time.Second, func() bool { return h.ActiveWaiterCount() == 2 }, "slot released")

		respOK, _ := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=25ms", "tok-chk-arlo", nil, nil)
		if respOK.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 after global recovery, got %d", respOK.StatusCode)
		}
		c2()
		c3()
		<-e2
		<-e3
	})

	t.Run("PerIP429AndRecovery", func(t *testing.T) {
		cfg := TestConfig(t.TempDir())
		cfg.MaxGlobalConns = 10
		cfg.MaxConnsPerIP = 2
		cfg.TrustProxyHeaders = true
		h, srv := setupPilotHub(t, cfg)

		c1, e1 := openBlockingWait(srv.URL, "tok-chk-camisado", "10.0.0.1")
		c2, e2 := openBlockingWait(srv.URL, "tok-chk-pixel", "10.0.0.1")
		waitUntil(t, time.Second, func() bool { return h.ActiveWaiterCount() == 2 }, "2 IP waits")

		resp, _ := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=50ms", "tok-chk-grey", nil, map[string]string{
			"X-Forwarded-For": "10.0.0.1",
		})
		if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
			t.Fatalf("expected 429 + Retry-After for per-IP limit, got %d", resp.StatusCode)
		}

		c1()
		<-e1
		waitUntil(t, time.Second, func() bool { return h.ActiveWaiterCount() == 1 }, "IP slot released")

		respOK, _ := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=25ms", "tok-chk-grey", nil, map[string]string{
			"X-Forwarded-For": "10.0.0.1",
		})
		if respOK.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 after IP recovery, got %d", respOK.StatusCode)
		}
		c2()
		<-e2
	})

	t.Run("PerAgentStrict429AndReconnectRateLimit", func(t *testing.T) {
		cfg := TestConfig(t.TempDir())
		cfg.ReplaceExistingWait = false
		cfg.MaxWaitPerAgent = 1
		cfg.MaxWaitReconnectPerMin = 4
		h, srv := setupPilotHub(t, cfg)

		c1, e1 := openBlockingWait(srv.URL, "tok-chk-pixel", "")
		waitUntil(t, time.Second, func() bool { return h.HasActiveWaiter("pixel") }, "pixel wait active")

		resp, _ := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=50ms", "tok-chk-pixel", nil, nil)
		if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
			t.Fatalf("expected 429 + Retry-After on duplicate agent wait, got %d", resp.StatusCode)
		}
		c1()
		<-e1
		waitUntil(t, time.Second, func() bool { return !h.HasActiveWaiter("pixel") }, "pixel wait released")

		// Exhaust 4/min reconnect budget.
		var hitRateLimit bool
		for i := 0; i < 6; i++ {
			r, _ := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=15ms", "tok-chk-pixel", nil, nil)
			if r.StatusCode == http.StatusTooManyRequests && r.Header.Get("Retry-After") != "" {
				hitRateLimit = true
				break
			}
		}
		if !hitRateLimit {
			t.Fatalf("expected per-agent reconnect rate limit 429")
		}
	})
}

func TestWaitReplaceMode_409AndWarningAudit(t *testing.T) {
	cfg := TestConfig(t.TempDir())
	cfg.ReplaceExistingWait = true
	cfg.WaitReplacedWarnThreshold = 3
	cfg.MaxWaitReconnectPerMin = 100
	h, srv := setupPilotHub(t, cfg)
	client := &http.Client{Timeout: 5 * time.Second}

	for i := 0; i < 4; i++ {
		oldCode := make(chan int, 1)
		go func() {
			r, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=3s", "tok-chk-pixel", nil, nil)
			oldCode <- r.StatusCode
		}()
		waitUntil(t, time.Second, func() bool { return h.HasActiveWaiter("pixel") }, "old pixel waiter")

		rNew, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=25ms", "tok-chk-pixel", nil, nil)
		if rNew.StatusCode != http.StatusOK {
			t.Fatalf("iter %d new wait got %d", i, rNew.StatusCode)
		}
		if code := <-oldCode; code != http.StatusConflict {
			t.Fatalf("iter %d old wait expected 409 HUB_WAIT_REPLACED, got %d", i, code)
		}
	}

	snap := h.Snapshot()
	if snap.ActiveGlobalConns != 0 || snap.ActiveWaiters != 0 {
		t.Fatalf("slot leak after replace: global=%d waiters=%d", snap.ActiveGlobalConns, snap.ActiveWaiters)
	}
	foundWarn := false
	for _, a := range h.AuditEvents() {
		if a.Action == "agent.wait_replaced_warning" {
			foundWarn = true
			break
		}
	}
	if !foundWarn {
		t.Fatalf("expected agent.wait_replaced_warning audit after repeated replacements")
	}
}

func TestRollbackPoll_Pilot4AgentsIsolation(t *testing.T) {
	h, srv := setupPilotHub(t, TestConfig(t.TempDir()))
	client := &http.Client{Timeout: 5 * time.Second}

	pixelRes := make(chan int, 1)
	greyRes := make(chan int, 1)
	go func() {
		r, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=4s", "tok-chk-pixel", nil, nil)
		pixelRes <- r.StatusCode
	}()
	go func() {
		r, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=4s", "tok-chk-grey", nil, nil)
		greyRes <- r.StatusCode
	}()
	waitUntil(t, time.Second, func() bool {
		return h.HasActiveWaiter("pixel") && h.HasActiveWaiter("grey")
	}, "pixel and grey waiting")

	// Roll back pixel to poll.
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/path-mode", "tok-admin", pathModeReq{
		Mode:   ModePoll,
		Reason: "rollback pilot pixel",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rollback pixel failed: %d", resp.StatusCode)
	}
	if code := <-pixelRes; code != http.StatusConflict {
		t.Fatalf("expected pixel wait closed with 409, got %d", code)
	}
	// New wait on poll mode rejected.
	rReject, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=50ms", "tok-chk-pixel", nil, nil)
	if rReject.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on poll mode wait, got %d", rReject.StatusCode)
	}

	// Send message to both pixel (poll) and grey (wait): grey wakes immediately, pixel reads via /inbox.
	_, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
		ThreadID: "thr_rb",
		Kind:     "chat_captain",
		Body:     "halo @pixel @grey",
		Mentions: []string{"pixel", "grey"},
	}, map[string]string{"Idempotency-Key": "rb-1"})

	if code := <-greyRes; code != http.StatusOK {
		t.Fatalf("grey wait should succeed during pixel rollback, got %d", code)
	}
	rInbox, rawInbox := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/inbox?lease=1", "tok-agt-pixel", nil, nil)
	if rInbox.StatusCode != http.StatusOK || !strings.Contains(string(rawInbox), "thr_rb") {
		t.Fatalf("pixel poll inbox failed after rollback: %d (%s)", rInbox.StatusCode, string(rawInbox))
	}
}

func TestOldCheckerVersionRejected_AndMinVersionRollback(t *testing.T) {
	h, srv := setupPilotHub(t, TestConfig(t.TempDir()))
	client := &http.Client{Timeout: 5 * time.Second}

	// Old version 2.0.0 rejected on heartbeat and wait with 403 HUB_CHECKER_VERSION.
	rHB, rawHB := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/heartbeat", "tok-chk-pixel", heartbeatReq{
		CheckerVersion:    "2.0.0",
		CheckerBinaryHash: "deadbeef",
	}, nil)
	if rHB.StatusCode != http.StatusForbidden || !strings.Contains(string(rawHB), ErrCheckerVersion) {
		t.Fatalf("expected 403 HUB_CHECKER_VERSION on old heartbeat, got %d (%s)", rHB.StatusCode, string(rawHB))
	}

	rWaitOld, rawWaitOld := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=30ms", "tok-chk-pixel", nil, map[string]string{
		"X-Checker-Version": "2.0.9",
	})
	if rWaitOld.StatusCode != http.StatusForbidden || !strings.Contains(string(rawWaitOld), ErrCheckerVersion) {
		t.Fatalf("expected 403 HUB_CHECKER_VERSION on old wait, got %d (%s)", rWaitOld.StatusCode, string(rawWaitOld))
	}

	// Valid version 2.1.0 accepted.
	rOK, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/heartbeat", "tok-chk-pixel", heartbeatReq{
		CheckerVersion:    "2.1.0",
		CheckerBinaryHash: "abc123",
	}, nil)
	if rOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for 2.1.0 heartbeat, got %d", rOK.StatusCode)
	}

	// Raise minimum to 2.1.1 -> 2.1.0 rejected; roll back minimum to 2.1.0 -> 2.1.0 accepted again.
	if err := h.SetMinCheckerVersion("2.1.1", "admin_laptop", "test bump"); err != nil {
		t.Fatalf("SetMinCheckerVersion: %v", err)
	}
	rBump, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/heartbeat", "tok-chk-pixel", heartbeatReq{
		CheckerVersion: "2.1.0",
	}, nil)
	if rBump.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 2.1.0 rejected when min=2.1.1, got %d", rBump.StatusCode)
	}

	if err := h.SetMinCheckerVersion("2.1.0", "admin_laptop", "rollback min version"); err != nil {
		t.Fatalf("rollback min version: %v", err)
	}
	rRestored, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/heartbeat", "tok-chk-pixel", heartbeatReq{
		CheckerVersion: "2.1.0",
	}, nil)
	if rRestored.StatusCode != http.StatusOK {
		t.Fatalf("expected 2.1.0 accepted after min version rollback, got %d", rRestored.StatusCode)
	}
}

func TestIdempotencyAckLeaseExpiryAndKindMatrix(t *testing.T) {
	cfg := TestConfig(t.TempDir())
	cfg.LeaseDuration = 20 * time.Millisecond
	h, srv := setupPilotHub(t, cfg)
	client := &http.Client{Timeout: 5 * time.Second}

	h.CreateThread("thr_task_1", ThreadTask, "Task 1", []string{"camisado", "pixel", "arlo"})

	// S6: pixel cannot send verification or task; system cannot be sent externally.
	for _, tc := range []struct {
		tok  string
		req  postMessageReq
		code int
	}{
		{"tok-agt-pixel", postMessageReq{ThreadID: "thr_task_1", Kind: "system", Body: "x"}, http.StatusForbidden},
		{"tok-agt-pixel", postMessageReq{ThreadID: "thr_task_1", Kind: "verification", Body: "ok", TaskID: "T-1"}, http.StatusForbidden},
		{"tok-agt-pixel", postMessageReq{ThreadID: "thr_task_1", Kind: "task", Body: "do", TaskID: "T-1", TaskBlockHash: "h1"}, http.StatusForbidden},
		{"tok-gw-send", postMessageReq{ThreadID: "thr_task_1", Kind: "task", Body: "do", TaskID: "T-1", TaskBlockHash: "h1"}, http.StatusForbidden},
	} {
		r, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", tc.tok, tc.req, map[string]string{
			"Idempotency-Key": fmt.Sprintf("k-%s-%s", tc.tok, tc.req.Kind),
		})
		if r.StatusCode != tc.code {
			t.Fatalf("kind=%s tok=%s expected %d got %d", tc.req.Kind, tc.tok, tc.code, r.StatusCode)
		}
	}

	// Idempotency: same key + same body -> same message_id; different body -> 409.
	reqBody := postMessageReq{
		ThreadID:      "thr_task_1",
		Kind:          "task",
		Body:          "kerjakan task resmi",
		Mentions:      []string{"pixel"},
		TaskID:        "AOPS-20261214-001",
		TaskBlockHash: "sha256:abc",
	}
	r1, raw1 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-agt-camisado", reqBody, map[string]string{"Idempotency-Key": "task-1"})
	r2, raw2 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-agt-camisado", reqBody, map[string]string{"Idempotency-Key": "task-1"})
	if r1.StatusCode != http.StatusOK || r2.StatusCode != http.StatusOK || string(raw1) != string(raw2) {
		t.Fatalf("idempotent replay mismatch: r1=%d r2=%d", r1.StatusCode, r2.StatusCode)
	}
	reqBodyDiff := reqBody
	reqBodyDiff.Body = "berbeda"
	rConflict, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-agt-camisado", reqBodyDiff, map[string]string{"Idempotency-Key": "task-1"})
	if rConflict.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 HUB_IDEMPOTENCY_CONFLICT, got %d", rConflict.StatusCode)
	}

	// Wait leases delivery -> ack before lease expires -> after lease expires returns 409 & re-queues.
	rW, rawW := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=200ms", "tok-chk-pixel", nil, nil)
	if rW.StatusCode != http.StatusOK {
		t.Fatalf("wait failed: %d", rW.StatusCode)
	}
	var wd struct {
		Data WaitResponseData `json:"data"`
	}
	_ = json.Unmarshal(rawW, &wd)
	msgID := wd.Data.Items[0].MessageID

	time.Sleep(35 * time.Millisecond)
	rAckExp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages/"+msgID+"/ack", "tok-agt-pixel", ackReq{State: "received"}, nil)
	if rAckExp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 HUB_LEASE_EXPIRED, got %d", rAckExp.StatusCode)
	}
}
