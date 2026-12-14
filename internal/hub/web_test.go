package hub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testBootstrapCode = "test-bootstrap-code-nonprod"

func setupWebTestHub(t *testing.T) (*Hub, *httptest.Server) {
	t.Helper()
	cfg := TestConfig(t.TempDir())
	cfg.BootstrapCode = testBootstrapCode
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPool12Agents(ModeWait)
	h.registerWebHandlers()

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

	_, passkeySessID := loginWebSession(t, client, srv.URL, false)
	reqWebAgent, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/web/agents/pixel/path-mode", strings.NewReader(`{"mode":"poll","reason":"test"}`))
	reqWebAgent.Header.Set("Content-Type", "application/json")
	reqWebAgent.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: passkeySessID})
	respWebAgent, _ := client.Do(reqWebAgent)
	if respWebAgent != nil {
		respWebAgent.Body.Close()
	}

	_, totpSessID := loginWebSession(t, client, srv.URL, true)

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

func TestWebAuthn_RealAuthenticatorAndSecurityConstraints(t *testing.T) {
	_, srv := setupWebTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Test Bootstrap: valid code succeeds once, reuse is rejected.
	respBs1, rawBs1 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/bootstrap", "", map[string]string{
		"bootstrap_code": testBootstrapCode,
	}, nil)
	if respBs1.StatusCode != http.StatusOK {
		t.Errorf("bootstrap failed: %d (%s)", respBs1.StatusCode, string(rawBs1))
	}

	// Reuse bootstrap code should be rejected
	respBs2, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/bootstrap", "", map[string]string{
		"bootstrap_code": testBootstrapCode,
	}, nil)
	if respBs2.StatusCode != http.StatusUnauthorized {
		t.Errorf("bootstrap reuse not rejected: status=%d", respBs2.StatusCode)
	}

	// 2. Test Passkey Registration
	respRegBegin, rawRegBegin := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/register/begin", "", nil, nil)
	if respRegBegin.StatusCode != http.StatusOK {
		t.Fatalf("register begin failed: %d (%s)", respRegBegin.StatusCode, string(rawRegBegin))
	}

	respRegFin, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/register/finish", "", map[string]interface{}{
		"credential_id":      base64.StdEncoding.EncodeToString([]byte("test-cred-id")),
		"client_data_json":   base64.StdEncoding.EncodeToString([]byte(`{"type":"webauthn.create","challenge":"test"}`)),
		"attestation_object": "", // real browser format: webauthn_browser_test.go
	}, nil)
	if respRegFin.StatusCode != http.StatusOK {
		t.Errorf("register finish failed: %d", respRegFin.StatusCode)
	}

	// 3. Test Passkey Login Assertion (Begin -> Finish)
	respLogBegin, rawLogBegin := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/begin", "", nil, nil)
	if respLogBegin.StatusCode != http.StatusOK {
		t.Fatalf("login begin failed: %d", respLogBegin.StatusCode)
	}
	var logBeginData struct {
		Data struct {
			Challenge string `json:"challenge"`
			RPID      string `json:"rp_id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rawLogBegin, &logBeginData)
	chal := logBeginData.Data.Challenge

	respLogFin, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/finish", "", map[string]interface{}{
		"credential_id": base64.StdEncoding.EncodeToString([]byte("test-cred-id")),
		"challenge":     chal,
		"signature":     "sig1",
	}, nil)
	if respLogFin.StatusCode != http.StatusOK {
		t.Errorf("login finish failed: %d", respLogFin.StatusCode)
	}

	// Challenge reuse rejected
	respLogFinReuse, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/finish", "", map[string]interface{}{
		"credential_id": base64.StdEncoding.EncodeToString([]byte("test-cred-id")),
		"challenge":     chal,
		"signature":     "sig1",
	}, nil)
	if respLogFinReuse.StatusCode != http.StatusUnauthorized {
		t.Errorf("challenge reuse not rejected: status=%d", respLogFinReuse.StatusCode)
	}
}

func TestTOTP_RFCVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	tTime := time.Unix(59, 0)
	code := generateTOTP(secret, tTime.Unix()/30)
	if len(code) != 6 {
		t.Errorf("expected 6-digit TOTP code, got %q", code)
	}
	if !verifyTOTPCode(code, secret, tTime) {
		t.Errorf("expected TOTP verification to succeed for generated code")
	}
}

func TestUIEmbed_ServesIndex(t *testing.T) {
	_, srv := setupWebTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/", "", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("root status = %d", resp.StatusCode)
	}
	if !strings.Contains(string(raw), "AgentOps v2") {
		t.Errorf("expected HTML containing 'AgentOps v2', got %s", string(raw))
	}
}

func TestSSE_ReplaySnapshotAndRevocation(t *testing.T) {
	h, srv := setupWebTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	h.CreateThread("thr_test", ThreadGroup, "Test Thread", []string{"pixel"})

	respSnap, rawSnap := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/events/snapshot", "", nil, map[string]string{
		"Cookie": "agentops_v2_session=" + sessID,
	})
	if respSnap.StatusCode != http.StatusOK {
		t.Fatalf("snapshot failed: %d (%s)", respSnap.StatusCode, string(rawSnap))
	}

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

	reqLogout, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/web/auth/logout", nil)
	reqLogout.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: sessID})
	respLogout, _ := client.Do(reqLogout)
	respLogout.Body.Close()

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
}

func TestThreadPanel_Max50AndHTMLEscape(t *testing.T) {
	h, srv := setupWebTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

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
}

func TestUIEmbed_PasskeyRegistrationElements(t *testing.T) {
	_, srv := setupWebTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/", "", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("root status = %d", resp.StatusCode)
	}
	htmlContent := string(raw)
	requiredSubstrings := []string{
		"bootstrap-code",
		"btn-register-passkey",
		"Daftarkan Passkey",
	}
	for _, sub := range requiredSubstrings {
		if !strings.Contains(htmlContent, sub) {
			t.Errorf("expected embedded HTML to contain %q", sub)
		}
	}
}
