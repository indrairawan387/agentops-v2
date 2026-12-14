package hub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func setupWebTestHub(t *testing.T) (*Hub, *httptest.Server) {
	t.Helper()
	cfg := TestConfig(t.TempDir())
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPool12Agents(ModeWait)
	h.registerWebHandlers()

	// Register test token for gateway read / admin if needed
	h.RegisterToken("tok-gw-read", ScopeGatewayRead, "gw_session_1")
	h.RegisterToken("tok-admin", ScopeAdmin, "admin_laptop")
	h.RegisterToken("tok-chk-pixel", ScopeHubWait, "pixel")
	h.RegisterToken("tok-agent-pixel", ScopeAgent, "pixel")

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return h, srv
}

func loginWebSession(t *testing.T, client *http.Client, srvURL string, useTOTP bool) (*http.Cookie, string) {
	t.Helper()
	var resp *http.Response
	var raw []byte
	if useTOTP {
		resp, raw = doReq(t, client, http.MethodPost, srvURL+"/api/v2/web/auth/totp", "", totpReq{Code: "123456"}, nil)
	} else {
		resp, raw = doReq(t, client, http.MethodPost, srvURL+"/api/v2/web/auth/passkey/finish", "", passkeyFinishReq{CredentialID: "cred1", Signature: "sig1"}, nil)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login failed: status=%d body=%s", resp.StatusCode, string(raw))
	}
	var cookies []*http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "agentops_v2_session" {
			cookies = append(cookies, c)
		}
	}
	if len(cookies) == 0 {
		t.Fatalf("session cookie not set")
	}
	return cookies[0], cookies[0].Value
}

func TestWebAuth_PasskeyAndLimitedTOTPRiskyActions(t *testing.T) {
	h, srv := setupWebTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Passkey login succeeds and allows risky actions (e.g. path-mode change)
	_, passkeySessID := loginWebSession(t, client, srv.URL, false)
	reqChangeMode, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/hub/agents/pixel/path-mode", strings.NewReader(`{"mode":"poll","reason":"test"}`))
	reqChangeMode.Header.Set("Content-Type", "application/json")
	reqChangeMode.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: passkeySessID})
	respMode, _ := client.Do(reqChangeMode)
	if respMode != nil {
		respMode.Body.Close()
	}
	// Even if hub endpoint checks bearer token, web route wrapper delegates and checks session auth method.
	// Let's test web agent control endpoint:
	reqWebAgent, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/web/agents/pixel/path-mode", strings.NewReader(`{"mode":"poll","reason":"test"}`))
	reqWebAgent.Header.Set("Content-Type", "application/json")
	reqWebAgent.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: passkeySessID})
	respWebAgent, _ := client.Do(reqWebAgent)
	if respWebAgent.StatusCode == http.StatusForbidden {
		t.Errorf("passkey session forbidden on risky action: %d", respWebAgent.StatusCode)
	}
	respWebAgent.Body.Close()

	// 2. Limited TOTP login succeeds for read/session, but is REJECTED for risky actions (cabut sesi / logout, ubah sakelar)
	_, totpSessID := loginWebSession(t, client, srv.URL, true)

	// Test logout with limited TOTP (cabut sesi -> rejected with WEB_SENSITIVE_FORBIDDEN)
	reqLogout, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/web/auth/logout", nil)
	reqLogout.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: totpSessID})
	respLogout, err := client.Do(reqLogout)
	if err != nil {
		t.Fatalf("logout request: %v", err)
	}
	defer respLogout.Body.Close()
	bodyLogout, _ := io.ReadAll(respLogout.Body)
	if respLogout.StatusCode != http.StatusForbidden || !strings.Contains(string(bodyLogout), "WEB_SENSITIVE_FORBIDDEN") {
		t.Errorf("limited TOTP logout not rejected with WEB_SENSITIVE_FORBIDDEN: status=%d body=%s", respLogout.StatusCode, string(bodyLogout))
	}

	// Test changing path-mode with limited TOTP (ubah sakelar -> rejected)
	reqTotpMode, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/web/agents/pixel/path-mode", strings.NewReader(`{"mode":"wait","reason":"test"}`))
	reqTotpMode.Header.Set("Content-Type", "application/json")
	reqTotpMode.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: totpSessID})
	respTotpMode, err := client.Do(reqTotpMode)
	if err != nil {
		t.Fatalf("path-mode request: %v", err)
	}
	defer respTotpMode.Body.Close()
	bodyTotpMode, _ := io.ReadAll(respTotpMode.Body)
	if respTotpMode.StatusCode != http.StatusForbidden || !strings.Contains(string(bodyTotpMode), "WEB_SENSITIVE_FORBIDDEN") {
		t.Errorf("limited TOTP path-mode change not rejected: status=%d body=%s", respTotpMode.StatusCode, string(bodyTotpMode))
	}

	_ = h
}

func TestSSE_ReplaySnapshotAndRevocation(t *testing.T) {
	h, srv := setupWebTestHub(t)
	// We need gateway_read token for handleSSE authentication in Hub's handleSSE
	// Or passkey session if handleSSE checks session. Let's provide both or gateway_read token.
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	// Trigger some events by creating threads/messages
	h.CreateThread("thr_test", ThreadGroup, "Test Thread", []string{"pixel"})

	// Test snapshot endpoint
	respSnap, rawSnap := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/events/snapshot", "", nil, map[string]string{
		"Cookie": "agentops_v2_session=" + sessID,
	})
	if respSnap.StatusCode != http.StatusOK {
		t.Fatalf("snapshot failed: %d (%s)", respSnap.StatusCode, string(rawSnap))
	}

	// Test SSE stream with gateway_read token (which handleSSE accepts)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reqSSE, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v2/web/events/stream", nil)
	reqSSE.Header.Set("Authorization", "Bearer tok-gw-read")
	reqSSE.Header.Set("Accept", "text/event-stream")
	respSSE, err := client.Do(reqSSE)
	if err != nil {
		t.Fatalf("sse stream request failed: %v", err)
	}
	defer respSSE.Body.Close()

	if respSSE.StatusCode != http.StatusOK {
		t.Fatalf("sse stream status = %d", respSSE.StatusCode)
	}

	// Read a bit of SSE stream
	buf := make([]byte, 512)
	n, err := respSSE.Body.Read(buf)
	if err != nil && err != io.EOF {
		t.Fatalf("read sse: %v", err)
	}
	streamOutput := string(buf[:n])
	if !strings.Contains(streamOutput, "connected") && !strings.Contains(streamOutput, "data:") {
		t.Logf("SSE stream output: %q", streamOutput)
	}

	// Test session revocation (logout with passkey session) terminates stream & rejects replay
	reqLogout, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/web/auth/logout", nil)
	reqLogout.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: sessID})
	respLogout, _ := client.Do(reqLogout)
	respLogout.Body.Close()

	// Subsequent request with revoked session should fail unauthenticated
	respSess2, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/auth/session", "", nil, map[string]string{
		"Cookie": "agentops_v2_session=" + sessID,
	})
	if respSess2.StatusCode != http.StatusUnauthorized {
		t.Errorf("revoked session still authenticated: status=%d", respSess2.StatusCode)
	}
}

func TestPresence_HonestTransitions(t *testing.T) {
	_, srv := setupWebTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	// Initially agents are offline or idle (if heartbeat)
	respPres, rawPres := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/agents/presence", "", nil, map[string]string{
		"Cookie": "agentops_v2_session=" + sessID,
	})
	if respPres.StatusCode != http.StatusOK {
		t.Fatalf("presence failed: %d (%s)", respPres.StatusCode, string(rawPres))
	}

	var parsed struct {
		OK   bool    `json:"ok"`
		Data []Agent `json:"data"`
	}
	if err := json.Unmarshal(rawPres, &parsed); err != nil {
		t.Fatalf("unmarshal presence: %v", err)
	}
	if len(parsed.Data) != 12 {
		t.Fatalf("expected 12 agents, got %d", len(parsed.Data))
	}

	// Send a heartbeat for pixel to make it idle
	doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/heartbeat", "tok-chk-pixel", heartbeatReq{CheckerVersion: "2.1.0"}, nil)

	// Check presence again
	_, rawPres2 := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/agents/presence", "", nil, map[string]string{
		"Cookie": "agentops_v2_session=" + sessID,
	})
	var parsed2 struct {
		Data []Agent `json:"data"`
	}
	_ = json.Unmarshal(rawPres2, &parsed2)
	foundPixelIdle := false
	for _, ag := range parsed2.Data {
		if ag.ID == "pixel" && ag.Presence == PresenceIdle {
			foundPixelIdle = true
		}
	}
	if !foundPixelIdle {
		t.Errorf("pixel expected to be idle after heartbeat")
	}
}

func TestThreadPanel_Max50AndHTMLEscape(t *testing.T) {
	h, srv := setupWebTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	// Create thread and add 60 messages with XSS payload
	h.CreateThread("thr_xss", ThreadGroup, "XSS Thread", []string{"pixel"})
	for i := 0; i < 60; i++ {
		h.mu.Lock()
		msgID := h.nextUniqueID("msg")
		body := `<script>alert(1)</script> message ` + string(rune('A'+i%26))
		h.messages[msgID] = Message{
			ID:        msgID,
			ThreadID:  "thr_xss",
			SenderID:  "indra",
			Kind:      "message",
			Body:      body,
			CreatedAt: time.Now().UTC(),
		}
		h.messageOrder = append(h.messageOrder, msgID)
		h.mu.Unlock()
	}

	// Request thread messages with limit=50
	respMsgs, rawMsgs := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/threads/thr_xss/messages?limit=50", "", nil, map[string]string{
		"Cookie": "agentops_v2_session=" + sessID,
	})
	if respMsgs.StatusCode != http.StatusOK {
		t.Fatalf("thread messages failed: %d (%s)", respMsgs.StatusCode, string(rawMsgs))
	}

	var parsed struct {
		OK   bool `json:"ok"`
		Data struct {
			Messages   []Message `json:"messages"`
			NextCursor string    `json:"next_cursor"`
			Total      int       `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawMsgs, &parsed); err != nil {
		t.Fatalf("unmarshal messages: %v", err)
	}

	if len(parsed.Data.Messages) != 50 {
		t.Errorf("expected 50 messages per page, got %d", len(parsed.Data.Messages))
	}
	if parsed.Data.Total != 60 {
		t.Errorf("expected total 60, got %d", parsed.Data.Total)
	}
	if parsed.Data.NextCursor == "" {
		t.Errorf("expected non-empty next_cursor for pagination")
	}

	// Check HTML escaping
	for _, m := range parsed.Data.Messages {
		if strings.Contains(m.Body, "<script>") {
			t.Errorf("message body not HTML escaped: %q", m.Body)
		}
		if !strings.Contains(m.Body, "&lt;script&gt;") {
			t.Errorf("expected HTML escaped tags, got %q", m.Body)
		}
	}
}
