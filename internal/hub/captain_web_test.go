package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func setupCaptainTestHub(t *testing.T) (*Hub, *httptest.Server) {
	t.Helper()
	cfg := TestConfig(t.TempDir())
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPool12Agents(ModeWait)
	h.registerWebHandlers()

	// Register tokens for gateway read/admin
	h.RegisterToken("tok-gw-read", ScopeGatewayRead, "gw_session_1")
	h.RegisterToken("tok-admin", ScopeAdmin, "admin_laptop")

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return h, srv
}

func TestCaptainSend_SuccessWithValidSession(t *testing.T) {
	h, srv := setupCaptainTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	reqBody := captainSendReq{
		Body:     "halo @arlo",
		Mentions: []string{"arlo"},
	}
	resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", reqBody, map[string]string{
		"Cookie":          "agentops_v2_session=" + sessID,
		"X-AgentOps-CSRF": "1",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("captain send failed: %d (%s)", resp.StatusCode, string(raw))
	}

	var result struct {
		OK         bool       `json:"ok"`
		MessageID  string     `json:"message_id"`
		ThreadID   string     `json:"thread_id"`
		Deliveries []Delivery `json:"deliveries"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !result.OK {
		t.Errorf("expected ok=true")
	}
	if result.MessageID == "" {
		t.Errorf("expected message_id")
	}
	if result.ThreadID != "thr_captain" {
		t.Errorf("expected thread_id=thr_captain, got %s", result.ThreadID)
	}
	if len(result.Deliveries) != 1 {
		t.Fatalf("expected 1 delivery, got %d", len(result.Deliveries))
	}
	if result.Deliveries[0].AgentID != "arlo" {
		t.Errorf("expected delivery to arlo, got %s", result.Deliveries[0].AgentID)
	}
	if result.Deliveries[0].Kind != string(KindChatCaptain) {
		t.Errorf("expected kind chat_captain, got %s", result.Deliveries[0].Kind)
	}

	h.mu.Lock()
	msg, msgOK := h.messages[result.MessageID]
	th, thOK := h.threads[result.ThreadID]
	h.mu.Unlock()
	if !msgOK {
		t.Fatalf("message %s not stored in hub", result.MessageID)
	}
	if msg.Kind != string(KindChatCaptain) || msg.SenderID != "indra" || msg.Body != "halo @arlo" {
		t.Errorf("unexpected stored message: %+v", msg)
	}
	if !thOK || th.Kind != ThreadCaptain || !th.Members["arlo"] {
		t.Errorf("unexpected captain thread state: ok=%v th=%+v", thOK, th)
	}

	// Second send reuses the same captain thread
	resp2, raw2 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", captainSendReq{
		Body:     "lanjut @arlo",
		Mentions: []string{"arlo"},
	}, map[string]string{
		"Cookie":          "agentops_v2_session=" + sessID,
		"X-AgentOps-CSRF": "1",
	})
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("second captain send failed: %d (%s)", resp2.StatusCode, string(raw2))
	}
	var result2 struct {
		OK       bool   `json:"ok"`
		ThreadID string `json:"thread_id"`
	}
	if err := json.Unmarshal(raw2, &result2); err != nil {
		t.Fatalf("unmarshal second response: %v", err)
	}
	if result2.ThreadID != result.ThreadID {
		t.Errorf("expected reused thread_id=%s, got %s", result.ThreadID, result2.ThreadID)
	}
}

func TestCaptainSend_WithoutSessionReturns401(t *testing.T) {
	_, srv := setupCaptainTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	reqBody := captainSendReq{
		Body:     "halo @arlo",
		Mentions: []string{"arlo"},
	}
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", reqBody, map[string]string{
		"X-AgentOps-CSRF": "1",
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401 without session, got %d", resp.StatusCode)
	}
}

func TestCaptainSend_WithoutCSRFReturns403(t *testing.T) {
	_, srv := setupCaptainTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	reqBody := captainSendReq{
		Body:     "halo @arlo",
		Mentions: []string{"arlo"},
	}
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", reqBody, map[string]string{
		"Cookie": "agentops_v2_session=" + sessID,
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("expected 403 without CSRF, got %d", resp.StatusCode)
	}
}

func TestCaptainSend_TooManyMentionsReturns400(t *testing.T) {
	_, srv := setupCaptainTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	reqBody := captainSendReq{
		Body:     "halo @camisado @pixel @grey @arlo",
		Mentions: []string{"camisado", "pixel", "grey", "arlo"},
	}
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", reqBody, map[string]string{
		"Cookie":          "agentops_v2_session=" + sessID,
		"X-AgentOps-CSRF": "1",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 for 4 mentions (>3), got %d", resp.StatusCode)
	}
}

func TestCaptainSend_UnknownMentionReturns400(t *testing.T) {
	_, srv := setupCaptainTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	reqBody := captainSendReq{
		Body:     "halo @unknownagent",
		Mentions: []string{"unknownagent"},
	}
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", reqBody, map[string]string{
		"Cookie":          "agentops_v2_session=" + sessID,
		"X-AgentOps-CSRF": "1",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 for unknown mention, got %d", resp.StatusCode)
	}
}

func TestCaptainSend_EmptyBodyReturns400(t *testing.T) {
	_, srv := setupCaptainTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	reqBody := captainSendReq{
		Body:     "",
		Mentions: []string{"arlo"},
	}
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", reqBody, map[string]string{
		"Cookie":          "agentops_v2_session=" + sessID,
		"X-AgentOps-CSRF": "1",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 for empty body, got %d", resp.StatusCode)
	}
}

func TestSSE_WithWebSessionCookieReturns200(t *testing.T) {
	_, srv := setupCaptainTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reqSSE, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v2/web/events/stream", nil)
	reqSSE.Header.Set("Accept", "text/event-stream")
	reqSSE.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: sessID})
	respSSE, err := client.Do(reqSSE)
	if err != nil {
		t.Fatalf("sse stream request failed: %v", err)
	}
	defer respSSE.Body.Close()

	if respSSE.StatusCode != http.StatusOK {
		t.Fatalf("sse stream status = %d, want 200", respSSE.StatusCode)
	}
	if !strings.Contains(respSSE.Header.Get("Content-Type"), "text/event-stream") {
		t.Errorf("expected text/event-stream content type, got %s", respSSE.Header.Get("Content-Type"))
	}

	line, err := bufio.NewReader(respSSE.Body).ReadString('\n')
	if err != nil {
		t.Fatalf("read initial sse line: %v", err)
	}
	if !strings.HasPrefix(line, ": connected") {
		t.Errorf("expected initial ': connected' comment, got %q", line)
	}
}

func TestSSE_WithoutAuthReturns401(t *testing.T) {
	_, srv := setupCaptainTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reqSSE, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v2/web/events/stream", nil)
	reqSSE.Header.Set("Accept", "text/event-stream")
	respSSE, err := client.Do(reqSSE)
	if err != nil {
		t.Fatalf("sse stream request failed: %v", err)
	}
	defer respSSE.Body.Close()

	if respSSE.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401 without auth, got %d", respSSE.StatusCode)
	}
}
