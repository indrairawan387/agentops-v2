package spikehub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func setupTestHub(cfg Config) (*Hub, *httptest.Server) {
	h := NewHub(cfg)
	agents := []struct {
		id, name, role string
	}{
		{"camisado", "Camisado", "Orkestrator"},
		{"pixel", "Pixel", "Planner"},
		{"grey", "Grey", "Builder"},
		{"arlo", "Arlo", "Verifier"},
		{"astra", "Astra", "Researcher"},
		{"lyra", "Lyra", "Infra"},
		{"arka", "Arka", "Data"},
		{"rasya", "R.A.S.Y.A", "UI/UX"},
		{"alva", "A.L.V.A", "Finance"},
		{"orion", "O.R.I.O.N", "Monitor"},
		{"raven", "R.A.V.E.N.", "Security"},
		{"zeta", "Zeta", "Sandbox"},
	}
	for _, a := range agents {
		h.AddAgent(a.id, a.name, a.role, ModeWait)
		h.RegisterToken("tok-chk-"+a.id, ScopeHubWait, a.id)
		h.RegisterToken("tok-agt-"+a.id, ScopeAgent, a.id)
	}
	h.RegisterToken("tok-gw-read", ScopeGatewayRead, "gw_session_1")
	h.RegisterToken("tok-gw-send", ScopeGatewayCaptainSend, "indra")
	h.RegisterToken("tok-admin", ScopeAdmin, "admin")

	srv := httptest.NewServer(h)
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

func Test12ConcurrentWaitsAndSSEDoNotBlockHealthzOrSend(t *testing.T) {
	h, srv := setupTestHub(DefaultConfig())
	defer srv.Close()

	client := &http.Client{Timeout: 10 * time.Second}
	agentIDs := []string{
		"camisado", "pixel", "grey", "arlo", "astra", "lyra",
		"arka", "rasya", "alva", "orion", "raven", "zeta",
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var wg sync.WaitGroup
	waitResults := make(chan struct {
		agent string
		code  int
		items int
	}, len(agentIDs))

	// Start 12 concurrent blocking wait connections.
	for _, id := range agentIDs {
		id := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=3s", nil)
			if err != nil {
				return
			}
			req.Header.Set("Authorization", "Bearer tok-chk-"+id)
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			var parsed struct {
				OK   bool             `json:"ok"`
				Data WaitResponseData `json:"data"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&parsed)
			waitResults <- struct {
				agent string
				code  int
				items int
			}{agent: id, code: resp.StatusCode, items: len(parsed.Data.Items)}
		}()
	}

	// Start 2 concurrent SSE streams.
	sseConnected := make(chan struct{}, 2)
	sseEvents := make(chan string, 16)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v2/web/events/stream", nil)
			if err != nil {
				return
			}
			req.Header.Set("Authorization", "Bearer tok-gw-read")
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			sseConnected <- struct{}{}
			buf := make([]byte, 4096)
			for {
				n, err := resp.Body.Read(buf)
				if n > 0 {
					sseEvents <- string(buf[:n])
				}
				if err != nil {
					return
				}
			}
		}()
	}

	waitUntil(t, 2*time.Second, func() bool {
		return h.activeWaiter.Load() == 12 && h.activeSSE.Load() == 2
	}, "12 active waiters and 2 active SSE streams")
	<-sseConnected
	<-sseConnected

	// While all 12 waits + 2 SSE streams are hanging, healthz and POST /messages must be fast.
	var maxHealthz time.Duration
	for i := 0; i < 10; i++ {
		t0 := time.Now()
		resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/healthz", "", nil, nil)
		d := time.Since(t0)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("healthz status = %d", resp.StatusCode)
		}
		if d > maxHealthz {
			maxHealthz = d
		}
	}
	if maxHealthz >= 50*time.Millisecond {
		t.Fatalf("healthz blocked while 12 waits + 2 SSE open: max=%v", maxHealthz)
	}

	t0 := time.Now()
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
		ThreadID: "thr_cap",
		Kind:     "chat_captain",
		Body:     "halo @pixel",
		Mentions: []string{"pixel"},
	}, nil)
	sendDur := time.Since(t0)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send status = %d", resp.StatusCode)
	}
	if sendDur >= 50*time.Millisecond {
		t.Fatalf("POST /messages blocked while 12 waits + 2 SSE open: dur=%v", sendDur)
	}

	// Pixel's wait must wake up immediately with 1 item.
	select {
	case res := <-waitResults:
		if res.agent != "pixel" || res.code != http.StatusOK || res.items != 1 {
			t.Fatalf("unexpected wake result: %+v", res)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("pixel wait did not wake within 1s")
	}

	// Verify SSE received message.created / delivery.state without blocking.
	gotSSE := false
	deadline := time.After(500 * time.Millisecond)
	for !gotSSE {
		select {
		case chunk := <-sseEvents:
			if strings.Contains(chunk, "message.created") {
				gotSSE = true
			}
		case <-deadline:
			t.Fatalf("SSE stream did not receive message.created")
		}
	}

	t.Logf("12 waits + 2 SSE active: max_healthz=%v, post_message=%v", maxHealthz, sendDur)

	cancel()
	wg.Wait()
}

func TestWaitDoesNotHoldGlobalMutexUnderConcurrency(t *testing.T) {
	h, srv := setupTestHub(DefaultConfig())
	defer srv.Close()

	client := &http.Client{Timeout: 10 * time.Second}
	agentIDs := []string{
		"camisado", "pixel", "grey", "arlo", "astra", "lyra",
		"arka", "rasya", "alva", "orion", "raven", "zeta",
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var waitWG sync.WaitGroup
	for _, id := range agentIDs {
		id := id
		waitWG.Add(1)
		go func() {
			defer waitWG.Done()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=3s", nil)
			req.Header.Set("Authorization", "Bearer tok-chk-"+id)
			resp, err := client.Do(req)
			if err == nil {
				resp.Body.Close()
			}
		}()
	}

	waitUntil(t, 2*time.Second, func() bool {
		return h.activeWaiter.Load() == 12
	}, "12 waiters active")

	// Hammer hub mutex and APIs concurrently while 12 waits are blocking for 3s.
	t0 := time.Now()
	var opsWG sync.WaitGroup
	for g := 0; g < 20; g++ {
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
						t.Errorf("healthz status = %d", resp.StatusCode)
					}
				case 1:
					resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/heartbeat", "tok-chk-pixel", nil, nil)
					if resp.StatusCode != http.StatusOK {
						t.Errorf("heartbeat status = %d", resp.StatusCode)
					}
				case 2:
					resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/agents/presence", "tok-gw-read", nil, nil)
					if resp.StatusCode != http.StatusOK {
						t.Errorf("presence status = %d", resp.StatusCode)
					}
				}
			}
		}()
	}
	opsWG.Wait()
	elapsed := time.Since(t0)

	if elapsed >= 1*time.Second {
		t.Fatalf("concurrent operations took %v while 3s waits were open (mutex contention suspected)", elapsed)
	}
	t.Logf("200 concurrent lock+API ops across 20 goroutines while 12 waits hung (3s): elapsed=%v", elapsed)

	cancel()
	waitWG.Wait()
}

func TestConnectionLimits_GlobalPerAgentPerIP_AndRecovery(t *testing.T) {
	openBlockingWait := func(t *testing.T, srvURL, token, xff string) (cancel func(), exited <-chan struct{}) {
		t.Helper()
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

	t.Run("GlobalLimit_503_AndRecovery", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.MaxGlobalConns = 3
		cfg.MaxWaitPerAgent = 2
		cfg.MaxConnsPerIP = 10
		h, srv := setupTestHub(cfg)
		defer srv.Close()

		c1, e1 := openBlockingWait(t, srv.URL, "tok-chk-camisado", "")
		c2, e2 := openBlockingWait(t, srv.URL, "tok-chk-pixel", "")
		c3, e3 := openBlockingWait(t, srv.URL, "tok-chk-grey", "")
		waitUntil(t, time.Second, func() bool { return h.activeWaiter.Load() == 3 }, "3 global waiters")

		resp, raw := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=100ms", "tok-chk-arlo", nil, nil)
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 when global full, got %d (%s)", resp.StatusCode, string(raw))
		}
		if resp.Header.Get("Retry-After") == "" {
			t.Fatalf("expected Retry-After header on 503")
		}

		// Release 1 slot and verify recovery.
		c1()
		<-e1
		waitUntil(t, time.Second, func() bool { return h.activeWaiter.Load() == 2 }, "global slots drop to 2")

		resp2, _ := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=50ms", "tok-chk-arlo", nil, nil)
		if resp2.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 after global recovery, got %d", resp2.StatusCode)
		}

		c2()
		c3()
		<-e2
		<-e3
	})

	t.Run("PerAgentLimit_429_AndRecovery", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.MaxGlobalConns = 10
		cfg.MaxWaitPerAgent = 1
		cfg.ReplaceExistingWait = false
		cfg.MaxConnsPerIP = 10
		h, srv := setupTestHub(cfg)
		defer srv.Close()

		c1, e1 := openBlockingWait(t, srv.URL, "tok-chk-pixel", "")
		waitUntil(t, time.Second, func() bool { return h.HasActiveWaiter("pixel") }, "pixel active waiter")

		resp, raw := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=100ms", "tok-chk-pixel", nil, nil)
		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("expected 429 when per-agent full, got %d (%s)", resp.StatusCode, string(raw))
		}
		if resp.Header.Get("Retry-After") == "" {
			t.Fatalf("expected Retry-After header on 429 per-agent")
		}

		c1()
		<-e1
		waitUntil(t, time.Second, func() bool { return !h.HasActiveWaiter("pixel") }, "pixel waiter released")

		resp2, _ := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=50ms", "tok-chk-pixel", nil, nil)
		if resp2.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 after per-agent recovery, got %d", resp2.StatusCode)
		}
	})

	t.Run("PerIPLimit_429_AndRecovery", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.MaxGlobalConns = 10
		cfg.MaxWaitPerAgent = 1
		cfg.MaxConnsPerIP = 2
		cfg.TrustProxyHeaders = true
		h, srv := setupTestHub(cfg)
		defer srv.Close()

		c1, e1 := openBlockingWait(t, srv.URL, "tok-chk-camisado", "10.10.0.5")
		c2, e2 := openBlockingWait(t, srv.URL, "tok-chk-pixel", "10.10.0.5")
		waitUntil(t, time.Second, func() bool { return h.activeWaiter.Load() == 2 }, "2 waiters from IP 10.10.0.5")

		// 3rd from same IP -> 429 + Retry-After.
		resp, raw := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=100ms", "tok-chk-grey", nil, map[string]string{
			"X-Forwarded-For": "10.10.0.5",
		})
		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("expected 429 when per-IP full, got %d (%s)", resp.StatusCode, string(raw))
		}
		if resp.Header.Get("Retry-After") == "" {
			t.Fatalf("expected Retry-After header on 429 per-IP")
		}

		// Different IP still succeeds.
		respOtherIP, _ := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=50ms", "tok-chk-arlo", nil, map[string]string{
			"X-Forwarded-For": "10.10.0.6",
		})
		if respOtherIP.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for different IP, got %d", respOtherIP.StatusCode)
		}

		// Release 1 slot from 10.10.0.5 -> recovers.
		c1()
		<-e1
		waitUntil(t, time.Second, func() bool { return h.activeWaiter.Load() == 1 }, "per-IP slot released")

		respRecovered, _ := doReq(t, &http.Client{}, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=50ms", "tok-chk-grey", nil, map[string]string{
			"X-Forwarded-For": "10.10.0.5",
		})
		if respRecovered.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 after per-IP recovery, got %d", respRecovered.StatusCode)
		}

		c2()
		<-e2
	})
}

func TestWaitReplaceMode_409(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ReplaceExistingWait = true
	h, srv := setupTestHub(cfg)
	defer srv.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	oldRes := make(chan int, 1)
	go func() {
		resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=3s", "tok-chk-pixel", nil, nil)
		oldRes <- resp.StatusCode
	}()
	waitUntil(t, time.Second, func() bool { return h.HasActiveWaiter("pixel") }, "old pixel waiter registered")

	newRes := make(chan int, 1)
	go func() {
		resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=100ms", "tok-chk-pixel", nil, nil)
		newRes <- resp.StatusCode
	}()

	if code := <-oldRes; code != http.StatusConflict {
		t.Fatalf("expected old wait to close with 409 HUB_WAIT_REPLACED, got %d", code)
	}
	if code := <-newRes; code != http.StatusOK {
		t.Fatalf("expected new wait to finish cleanly with 200, got %d", code)
	}
}

func TestDetectionLatency_AtLeast50Samples(t *testing.T) {
	h, srv := setupTestHub(DefaultConfig())
	defer srv.Close()

	// Persistent HTTP client with keep-alive like real checker/gateway.
	tr := &http.Transport{
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 16,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}

	const samples = 60
	latencies := make([]time.Duration, 0, samples)

	for i := 0; i < samples; i++ {
		waitDone := make(chan struct {
			t1   time.Time
			code int
			resp WaitResponseData
		}, 1)

		go func() {
			resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=5s", "tok-chk-pixel", nil, nil)
			t1 := time.Now()
			var parsed struct {
				OK   bool             `json:"ok"`
				Data WaitResponseData `json:"data"`
			}
			_ = json.Unmarshal(raw, &parsed)
			waitDone <- struct {
				t1   time.Time
				code int
				resp WaitResponseData
			}{t1: t1, code: resp.StatusCode, resp: parsed.Data}
		}()

		waitUntil(t, time.Second, func() bool { return h.HasActiveWaiter("pixel") }, "pixel waiter registered")

		t0 := time.Now()
		resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
			ThreadID: "thr_lat",
			Kind:     "chat_captain",
			Body:     fmt.Sprintf("ping #%d @pixel", i),
			Mentions: []string{"pixel"},
		}, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("sample %d send status = %d", i, resp.StatusCode)
		}

		res := <-waitDone
		if res.code != http.StatusOK || len(res.resp.Items) != 1 {
			t.Fatalf("sample %d wait invalid: code=%d items=%d", i, res.code, len(res.resp.Items))
		}
		latencies = append(latencies, res.t1.Sub(t0))
	}

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p50 := latencies[(len(latencies)*50)/100]
	p95Idx := (len(latencies) * 95) / 100
	if p95Idx >= len(latencies) {
		p95Idx = len(latencies) - 1
	}
	p95 := latencies[p95Idx]
	minL := latencies[0]
	maxL := latencies[len(latencies)-1]
	var sum time.Duration
	for _, l := range latencies {
		sum += l
	}
	mean := sum / time.Duration(len(latencies))

	t.Logf("Detection latency (%d samples, loopback): min=%v p50=%v p95=%v max=%v mean=%v",
		samples, minL, p50, p95, maxL, mean)

	if p50 >= 1*time.Second {
		t.Fatalf("p50 latency %v >= 1s target", p50)
	}
	if p95 >= 2*time.Second {
		t.Fatalf("p95 latency %v >= 2s target", p95)
	}
}

func TestZeroFalseWakeups_TimeoutAndHeartbeat(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SSEHeartbeatPeriod = 40 * time.Millisecond
	h, srv := setupTestHub(cfg)
	defer srv.Close()

	client := &http.Client{Timeout: 5 * time.Second}

	// Open SSE briefly to ensure SSE heartbeat comments don't trigger wakeups/events.
	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	sseDone := make(chan struct{})
	go func() {
		defer close(sseDone)
		req, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, srv.URL+"/api/v2/web/events/stream", nil)
		req.Header.Set("Authorization", "Bearer tok-gw-read")
		resp, err := client.Do(req)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()

	waitRes := make(chan WaitResponseData, 1)
	go func() {
		resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=160ms", "tok-chk-pixel", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("wait timeout status = %d", resp.StatusCode)
		}
		var parsed struct {
			OK   bool             `json:"ok"`
			Data WaitResponseData `json:"data"`
		}
		_ = json.Unmarshal(raw, &parsed)
		waitRes <- parsed.Data
	}()

	waitUntil(t, time.Second, func() bool { return h.HasActiveWaiter("pixel") }, "pixel waiter registered")

	// Send 3 heartbeats while wait is hanging; must NOT wake wait or increment wake_count.
	for i := 0; i < 3; i++ {
		resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/heartbeat", "tok-chk-pixel", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("heartbeat status = %d", resp.StatusCode)
		}
		time.Sleep(25 * time.Millisecond)
	}

	res := <-waitRes
	sseCancel()
	<-sseDone

	if len(res.Items) != 0 || res.WakeAgent {
		t.Fatalf("expected empty timeout without wake, got items=%d wake=%v", len(res.Items), res.WakeAgent)
	}
	snap := h.Snapshot()
	if snap.AgentWakeCounts["pixel"] != 0 {
		t.Fatalf("expected 0 wakeups for pixel, got %d", snap.AgentWakeCounts["pixel"])
	}
	for _, ev := range h.Events() {
		if ev.Type == "message.created" || ev.Type == "delivery.state" {
			t.Fatalf("unexpected message/delivery event during empty timeout + heartbeat: %+v", ev)
		}
	}
}

func TestShadowMode_S2_NoLeaseNoAttemptNoWake(t *testing.T) {
	h, srv := setupTestHub(DefaultConfig())
	defer srv.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// Switch pixel to shadow mode.
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/path-mode", "tok-admin", pathModeReq{Mode: ModeShadow}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set shadow mode failed: %d", resp.StatusCode)
	}

	// Case A: Shadow wait hanging BEFORE message arrives.
	shadowDone := make(chan WaitResponseData, 1)
	go func() {
		r, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=2s", "tok-chk-pixel", nil, nil)
		if r.StatusCode != http.StatusOK {
			t.Errorf("shadow wait status = %d", r.StatusCode)
		}
		var parsed struct {
			OK   bool             `json:"ok"`
			Data WaitResponseData `json:"data"`
		}
		_ = json.Unmarshal(raw, &parsed)
		shadowDone <- parsed.Data
	}()
	waitUntil(t, time.Second, func() bool { return h.HasActiveWaiter("pixel") }, "shadow waiter registered")

	// Send message targeting pixel.
	resp, sendRaw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
		ThreadID: "thr_shadow",
		Kind:     "chat_captain",
		Body:     "uji shadow @pixel",
		Mentions: []string{"pixel"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send failed: %d", resp.StatusCode)
	}
	var sendParsed struct {
		OK   bool `json:"ok"`
		Data struct {
			Deliveries []Delivery `json:"deliveries"`
		} `json:"data"`
	}
	_ = json.Unmarshal(sendRaw, &sendParsed)
	dlvID := sendParsed.Data.Deliveries[0].ID

	// Wait for shadow observation response.
	obsResp := <-shadowDone
	if !obsResp.Shadow || obsResp.WakeAgent || len(obsResp.Items) != 0 || len(obsResp.ShadowObservations) != 1 {
		t.Fatalf("unexpected shadow response: %+v", obsResp)
	}
	if obsResp.ShadowObservations[0].DeliveryID != dlvID {
		t.Fatalf("shadow observed wrong delivery: got %s want %s", obsResp.ShadowObservations[0].DeliveryID, dlvID)
	}

	// S2 PROOF: Delivery state, attempt_count, lease_expires_at, wake_count, and presence MUST NOT mutate.
	afterShadow := h.Snapshot()
	dlv := afterShadow.Deliveries[dlvID]
	if dlv.State != DeliveryQueued {
		t.Fatalf("S2 VIOLATION: shadow mutated delivery state to %s (want queued)", dlv.State)
	}
	if dlv.AttemptCount != 0 {
		t.Fatalf("S2 VIOLATION: shadow mutated attempt_count to %d (want 0)", dlv.AttemptCount)
	}
	if !dlv.LeaseExpiresAt.IsZero() {
		t.Fatalf("S2 VIOLATION: shadow set lease_expires_at=%v", dlv.LeaseExpiresAt)
	}
	if afterShadow.AgentWakeCounts["pixel"] != 0 {
		t.Fatalf("S2 VIOLATION: shadow incremented wake_count=%d", afterShadow.AgentWakeCounts["pixel"])
	}
	if afterShadow.AgentPresences["pixel"] == PresenceWorking {
		t.Fatalf("S2 VIOLATION: shadow set presence=working")
	}

	// Verify legacy poll path still sees and leases the exact untouched queued delivery.
	resp, inboxRaw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/inbox?lease=1", "tok-agt-pixel", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("inbox poll failed: %d", resp.StatusCode)
	}
	var inboxParsed struct {
		OK   bool `json:"ok"`
		Data struct {
			Items []Delivery `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(inboxRaw, &inboxParsed)
	if len(inboxParsed.Data.Items) != 1 || inboxParsed.Data.Items[0].ID != dlvID || inboxParsed.Data.Items[0].AttemptCount != 1 {
		t.Fatalf("legacy poll could not lease untouched shadow delivery: %+v", inboxParsed.Data.Items)
	}

	// Case B: Message queued BEFORE shadow wait connects.
	resp, sendRaw2 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
		ThreadID: "thr_shadow2",
		Kind:     "chat_captain",
		Body:     "uji shadow pre-queued @pixel",
		Mentions: []string{"pixel"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send2 failed: %d", resp.StatusCode)
	}
	var sendParsed2 struct {
		OK   bool `json:"ok"`
		Data struct {
			Deliveries []Delivery `json:"deliveries"`
		} `json:"data"`
	}
	_ = json.Unmarshal(sendRaw2, &sendParsed2)
	dlvID2 := sendParsed2.Data.Deliveries[0].ID

	beforeWake := h.Snapshot().AgentWakeCounts["pixel"]
	resp, waitRaw2 := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=500ms", "tok-chk-pixel", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("shadow wait2 status = %d", resp.StatusCode)
	}
	var waitParsed2 struct {
		OK   bool             `json:"ok"`
		Data WaitResponseData `json:"data"`
	}
	_ = json.Unmarshal(waitRaw2, &waitParsed2)
	if !waitParsed2.Data.Shadow || waitParsed2.Data.WakeAgent || len(waitParsed2.Data.Items) != 0 || len(waitParsed2.Data.ShadowObservations) != 1 {
		t.Fatalf("unexpected pre-queued shadow response: %+v", waitParsed2.Data)
	}
	snap2 := h.Snapshot()
	if snap2.Deliveries[dlvID2].State != DeliveryQueued || snap2.Deliveries[dlvID2].AttemptCount != 0 || snap2.AgentWakeCounts["pixel"] != beforeWake {
		t.Fatalf("S2 VIOLATION on pre-queued shadow wait: dlv=%+v wake_before=%d wake_after=%d",
			snap2.Deliveries[dlvID2], beforeWake, snap2.AgentWakeCounts["pixel"])
	}
}

func TestPerAgentRollbackAndPause_OtherAgentsUnaffected(t *testing.T) {
	h, srv := setupTestHub(DefaultConfig())
	defer srv.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// Part A: Pause pixel while camisado stays active.
	pixelRes := make(chan int, 1)
	camisadoRes := make(chan int, 1)
	go func() {
		r, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=5s", "tok-chk-pixel", nil, nil)
		pixelRes <- r.StatusCode
	}()
	go func() {
		r, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=5s", "tok-chk-camisado", nil, nil)
		camisadoRes <- r.StatusCode
	}()
	waitUntil(t, time.Second, func() bool {
		return h.HasActiveWaiter("pixel") && h.HasActiveWaiter("camisado")
	}, "pixel and camisado waiting")

	// Pause pixel -> hanging wait must break immediately with 423 HUB_PAUSED.
	t0 := time.Now()
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/pause", "tok-admin", pauseReq{Paused: true}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pause pixel failed: %d", resp.StatusCode)
	}
	select {
	case code := <-pixelRes:
		if code != http.StatusLocked {
			t.Fatalf("expected paused wait to close with 423, got %d", code)
		}
		if time.Since(t0) > 500*time.Millisecond {
			t.Fatalf("paused wait took too long to break: %v", time.Since(t0))
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("pixel wait did not disconnect upon pause")
	}

	// New wait while paused is immediately rejected.
	resp, _ = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=1s", "tok-chk-pixel", nil, nil)
	if resp.StatusCode != http.StatusLocked {
		t.Fatalf("expected 423 while paused, got %d", resp.StatusCode)
	}

	// Camisado must remain unaffected and receive message.
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
		ThreadID: "thr_rb1",
		Kind:     "message",
		Body:     "camisado tetap jalan",
		Mentions: []string{"camisado"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send camisado failed: %d", resp.StatusCode)
	}
	if code := <-camisadoRes; code != http.StatusOK {
		t.Fatalf("expected camisado wait 200, got %d", code)
	}

	// Unpause pixel -> recovers.
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/pause", "tok-admin", pauseReq{Paused: false}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unpause pixel failed: %d", resp.StatusCode)
	}

	// Part B: Rollback path_mode wait -> poll -> wait.
	pixelWait2 := make(chan int, 1)
	camisadoWait2 := make(chan int, 1)
	go func() {
		r, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=5s", "tok-chk-pixel", nil, nil)
		pixelWait2 <- r.StatusCode
	}()
	go func() {
		r, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=5s", "tok-chk-camisado", nil, nil)
		camisadoWait2 <- r.StatusCode
	}()
	waitUntil(t, time.Second, func() bool {
		return h.HasActiveWaiter("pixel") && h.HasActiveWaiter("camisado")
	}, "pixel and camisado waiting before rollback")

	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/path-mode", "tok-admin", pathModeReq{Mode: ModePoll}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rollback pixel to poll failed: %d", resp.StatusCode)
	}
	if code := <-pixelWait2; code != http.StatusConflict {
		t.Fatalf("expected rolled-back pixel wait to break with 409, got %d", code)
	}
	// New wait in poll mode rejected.
	resp, _ = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=1s", "tok-chk-pixel", nil, nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for wait in poll mode, got %d", resp.StatusCode)
	}

	// Camisado still unaffected.
	_, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
		ThreadID: "thr_rb2",
		Kind:     "message",
		Body:     "camisado masih jalan",
		Mentions: []string{"camisado"},
	}, nil)
	if code := <-camisadoWait2; code != http.StatusOK {
		t.Fatalf("expected camisado wait 200 during pixel rollback, got %d", code)
	}

	// Re-enable pixel back to wait -> recovers.
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/path-mode", "tok-admin", pathModeReq{Mode: ModeWait}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("restore pixel to wait failed: %d", resp.StatusCode)
	}
	pixelRecovered := make(chan int, 1)
	go func() {
		r, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=3s", "tok-chk-pixel", nil, nil)
		pixelRecovered <- r.StatusCode
	}()
	waitUntil(t, time.Second, func() bool { return h.HasActiveWaiter("pixel") }, "pixel recovered waiter")
	_, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send", postMessageReq{
		ThreadID: "thr_rb3",
		Kind:     "message",
		Body:     "pixel pulih",
		Mentions: []string{"pixel"},
	}, nil)
	if code := <-pixelRecovered; code != http.StatusOK {
		t.Fatalf("expected recovered pixel wait 200, got %d", code)
	}
}

func TestProxyTimeoutSimulation_S1_Caddy10sVs25s(t *testing.T) {
	_, hubSrv := setupTestHub(DefaultConfig())
	defer hubSrv.Close()

	targetURL, err := url.Parse(hubSrv.URL)
	if err != nil {
		t.Fatalf("parse hub URL: %v", err)
	}

	newProxyWithTimeout := func(respHdrTimeout time.Duration) *httptest.Server {
		rp := httputil.NewSingleHostReverseProxy(targetURL)
		rp.Transport = &http.Transport{
			DialContext: (&net.Dialer{
				Timeout: 2 * time.Second,
			}).DialContext,
			ResponseHeaderTimeout: respHdrTimeout,
		}
		return httptest.NewServer(rp)
	}

	// Scaled simulation (100ms proxy timeout < 250ms wait timeout, analogous to Caddy 10s < 25s wait):
	// Proxy cuts connection with 502 Bad Gateway before hub_wait returns.
	shortProxy := newProxyWithTimeout(80 * time.Millisecond)
	defer shortProxy.Close()

	respShort, _ := doReq(t, &http.Client{Timeout: 5 * time.Second}, http.MethodGet, shortProxy.URL+"/api/v2/hub/wait?timeout=250ms", "tok-chk-pixel", nil, nil)
	if respShort.StatusCode != http.StatusBadGateway && respShort.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("expected 502/504 when proxy timeout < wait timeout, got %d", respShort.StatusCode)
	}

	// Proxy timeout > wait timeout (500ms > 250ms, analogous to Caddy 35s-40s > 25s wait):
	// Clean 200 OK {items: []}.
	longProxy := newProxyWithTimeout(500 * time.Millisecond)
	defer longProxy.Close()

	respLong, rawLong := doReq(t, &http.Client{Timeout: 5 * time.Second}, http.MethodGet, longProxy.URL+"/api/v2/hub/wait?timeout=250ms", "tok-chk-pixel", nil, nil)
	if respLong.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 when proxy timeout > wait timeout, got %d (%s)", respLong.StatusCode, string(rawLong))
	}
}

func TestCheckerScopeIsolation(t *testing.T) {
	_, srv := setupTestHub(DefaultConfig())
	defer srv.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	checks := []struct {
		method string
		path   string
		body   interface{}
	}{
		{http.MethodGet, "/api/v2/hub/inbox", nil},
		{http.MethodPost, "/api/v2/hub/messages", postMessageReq{ThreadID: "t", Body: "hi", Mentions: []string{"pixel"}}},
		{http.MethodPost, "/api/v2/hub/agents/pixel/pause", pauseReq{Paused: true}},
		{http.MethodPost, "/api/v2/hub/agents/pixel/path-mode", pathModeReq{Mode: ModePoll}},
		{http.MethodGet, "/api/v2/web/events/stream", nil},
	}

	for _, c := range checks {
		resp, _ := doReq(t, client, c.method, srv.URL+c.path, "tok-chk-pixel", c.body, nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("checker token allowed on %s %s (got %d, want 403)", c.method, c.path, resp.StatusCode)
		}
	}
}
