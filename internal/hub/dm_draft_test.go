package hub

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDM_Send_Arlo verifies DM to Arlo creates separate DM thread
func TestDM_Send_Arlo(t *testing.T) {
	h, cookie := dmDraftTestHub(t)

	req := httptest.NewRequest("POST", "/api/v2/web/dm/send", strings.NewReader(`{
		"agent_id": "arlo",
		"body": "Halo Arlo, gimana kabar?"
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-AgentOps-CSRF", "1")
	req.AddCookie(cookie)
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("got status %d; want 200", w.Code)
	}

	var resp map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("parse response failed: %v", err)
	}

	if ok, _ := resp["ok"].(bool); !ok {
		t.Fatalf("ok != true: %v", resp)
	}

	if _, ok := resp["message_id"].(string); !ok {
		t.Fatalf("missing message_id: %v", resp)
	}

	threadID, ok := resp["thread_id"].(string)
	if !ok {
		t.Fatalf("missing thread_id: %v", resp)
	}

	if !strings.HasPrefix(threadID, "dm_") {
		t.Fatalf("invalid thread ID: %s; must start with dm_", threadID)
	}

	if !strings.HasSuffix(threadID, "arlo") {
		t.Fatalf("invalid agent ID in thread: %s; must end with arlo", threadID)
	}

	// Verify thread is DM kind
	th := h.threads[threadID]
	if th == nil {
		t.Fatalf("thread %s not found in hub.threads", threadID)
	}
	if th.Kind != ThreadDM {
		t.Fatalf("thread kind should be DM, got %s", th.Kind)
	}
	if !th.Members["indra"] || !th.Members["arlo"] {
		t.Fatalf("thread members missing indra or arlo")
	}
}

// TestDM_Send_KnownAgent verifies DM to all pilot agents works
func TestDM_Send_KnownAgent(t *testing.T) {
	h, cookie := dmDraftTestHub(t)

	agents := []string{"camisado", "pixel", "grey"}

	for _, agentID := range agents {
		t.Run(agentID, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/api/v2/web/dm/send", strings.NewReader(`{
				"agent_id": "`+agentID+`",
				"body": "Pesan ke `+agentID+`"
			}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-AgentOps-CSRF", "1")
			req.AddCookie(cookie)
			w := httptest.NewRecorder()

			h.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("got status %d; want 200", w.Code)
			}

			var resp map[string]interface{}
			if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
				t.Fatalf("parse response failed: %v", err)
			}

			if _, ok := resp["thread_id"].(string); !ok {
				t.Fatalf("missing thread_id: %v", resp)
			}

			threadID := resp["thread_id"].(string)
			if _, exists := h.threads[threadID]; !exists {
				t.Fatalf("thread %s not found in hub.threads", threadID)
			}
		})
	}
}

// TestDM_Send_UnknownAgent verifies unknown agent is rejected
func TestDM_Send_UnknownAgent(t *testing.T) {
	h, cookie := dmDraftTestHub(t)

	req := httptest.NewRequest("POST", "/api/v2/web/dm/send", strings.NewReader(`{
		"agent_id": "unknown_agent",
		"body": "Pesan ke agen tidak dikenal"
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-AgentOps-CSRF", "1")
	w := httptest.NewRecorder()
	req.AddCookie(cookie)

	h.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("got status %d; want 404", w.Code)
	}

	var resp map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("parse response failed: %v", err)
	}

	errObj, ok := resp["error"].(map[string]interface{})
	if !ok {
		t.Fatalf("error field missing or not object: %v", resp)
	}
	if errObj["code"] != "HUB_NOT_FOUND" {
		t.Fatalf("error code not HUB_NOT_FOUND: %v", errObj)
	}
}

// TestDM_Send_EmptyBody verifies empty body is rejected
func TestDM_Send_EmptyBody(t *testing.T) {
	h, cookie := dmDraftTestHub(t)

	req := httptest.NewRequest("POST", "/api/v2/web/dm/send", strings.NewReader(`{
		"agent_id": "arlo",
		"body": "   "
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-AgentOps-CSRF", "1")
	req.AddCookie(cookie)
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("got status %d; want 400", w.Code)
	}

	var resp map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("parse response failed: %v", err)
	}

	errObj, ok := resp["error"].(map[string]interface{})
	if !ok {
		t.Fatalf("error field missing or not object: %v", resp)
	}
	if errObj["code"] != "HUB_BAD_REQUEST" {
		t.Fatalf("error code not HUB_BAD_REQUEST: %v", errObj)
	}
}

// TestDM_Send_NoSession verifies 401 without session cookie
func TestDM_Send_NoSession(t *testing.T) {
	h, _ := NewHub(TestConfig("/tmp/agentops-v2-test-dm-nosess"))
	h.RegisterPilot4Agents(ModeWait)

	req := httptest.NewRequest("POST", "/api/v2/web/dm/send", strings.NewReader(`{
		"agent_id": "arlo",
		"body": "Pesan tanpa sesi"
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-AgentOps-CSRF", "1")
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("got status %d; want 401", w.Code)
	}
}

// TestDM_Send_NoCSRF verifies 403 without CSRF header
func TestDM_Send_NoCSRF(t *testing.T) {
	h, cookie := dmDraftTestHub(t)

	req := httptest.NewRequest("POST", "/api/v2/web/dm/send", strings.NewReader(`{
		"agent_id": "arlo",
		"body": "Pesan tanpa CSRF header"
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("got status %d; want 403", w.Code)
	}

	var resp map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("parse response failed: %v", err)
	}

	errObj, ok := resp["error"].(map[string]interface{})
	if !ok {
		t.Fatalf("error field missing or not object: %v", resp)
	}
	if errObj["code"] != "WEB_CSRF_REQUIRED" {
		t.Fatalf("error code not WEB_CSRF_REQUIRED: %v", errObj)
	}
}

// TestTask_DraftOnCaptainSend verifies /tugas creates draft in captain/send
func TestTask_DraftOnCaptainSend(t *testing.T) {
	h, cookie := dmDraftTestHub(t)

	body := "/tugas perkenalkan diri Anda sejenak"

	req := httptest.NewRequest("POST", "/api/v2/web/captain/send", strings.NewReader(`{
		"body": "`+body+`"
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-AgentOps-CSRF", "1")
	req.AddCookie(cookie)
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("got status %d; want 200", w.Code)
	}

	var resp map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("parse response failed: %v", err)
	}

	if ok, _ := resp["ok"].(bool); !ok {
		t.Fatalf("ok != true: %v", resp)
	}

	// Should return draft_id, not message_id
	if _, ok := resp["message_id"].(string); ok {
		t.Fatalf("draft should not have message_id")
	}

	draftID, ok := resp["draft_id"].(string)
	if !ok {
		t.Fatalf("draft should have draft_id")
	}

	if _, exists := h.taskDrafts[draftID]; !exists {
		t.Fatalf("draft %s not found in hub.taskDrafts", draftID)
	}

	draft := h.taskDrafts[draftID]
	if draft.Status != "draft" {
		t.Fatalf("draft status should be 'draft', got %s", draft.Status)
	}

	if draft.Body != body {
		t.Fatalf("draft body mismatch")
	}

	// Drafts should not write to INBOX (no deliveries created)
	if len(h.deliveries) != 0 {
		t.Fatalf("draft should not create deliveries: got %d deliveries", len(h.deliveries))
	}
}

// TestTask_DraftOnDM verifies /tugas creates draft in dm/send
func TestTask_DraftOnDM(t *testing.T) {
	h, cookie := dmDraftTestHub(t)

	body := "/tugas masukkan data bulanan ke sistem"

	req := httptest.NewRequest("POST", "/api/v2/web/dm/send", strings.NewReader(`{
		"agent_id": "grey",
		"body": "`+body+`"
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-AgentOps-CSRF", "1")
	req.AddCookie(cookie)
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("got status %d; want 200", w.Code)
	}

	var resp map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("parse response failed: %v", err)
	}

	draftID, ok := resp["draft_id"].(string)
	if !ok {
		t.Fatalf("draft should have draft_id")
	}

	if _, exists := h.taskDrafts[draftID]; !exists {
		t.Fatalf("draft %s not found in hub.taskDrafts", draftID)
	}

	draft := h.taskDrafts[draftID]
	if draft.Status != "draft" {
		t.Fatalf("draft status should be 'draft', got %s", draft.Status)
	}

	// Drafts should not create deliveries
	if len(h.deliveries) != 0 {
		t.Fatalf("draft should not create deliveries: got %d deliveries", len(h.deliveries))
	}
}

// TestDrafts_GetAll verifies GET /api/v2/web/drafts returns all drafts
func TestDrafts_GetAll(t *testing.T) {
	h, cookie := dmDraftTestHub(t)

	drafts := []string{
		"/tugas tugas topik awal v1",
		"/tugas kirim laporan mingguan",
		"/tugas verifikasi data masuk",
	}

	for _, body := range drafts {
		req := httptest.NewRequest("POST", "/api/v2/web/captain/send", strings.NewReader(`{
			"body": "`+body+`"
		}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-AgentOps-CSRF", "1")
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("got status %d; want 200", w.Code)
		}
	}

	// Get all drafts
	req := httptest.NewRequest("GET", "/api/v2/web/drafts", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("got status %d; want 200", w.Code)
	}

	var resp map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("parse response failed: %v", err)
	}

	data, ok := resp["data"].([]interface{})
	if !ok {
		t.Fatalf("response missing 'data' array field")
	}

	if len(data) != len(drafts) {
		t.Fatalf("expected %d drafts, got %d", len(drafts), len(data))
	}

	// Verify each draft
	for i, d := range data {
		draftData, ok := d.(map[string]interface{})
		if !ok {
			t.Errorf("draft %d not a map: %v", i, d)
			continue
		}
		if draftData["status"] != "draft" {
			t.Errorf("draft %d should have status 'draft', got %v", i, draftData["status"])
		}
		if draftData["created_by"] != "indra" {
			t.Errorf("draft %d should have created_by 'indra', got %v", i, draftData["created_by"])
		}
	}
}

// dmDraftTestHub creates a hub with authenticated web session and returns hub + session cookie
func dmDraftTestHub(t *testing.T) (*Hub, *http.Cookie) {
	t.Helper()
	h, err := NewHub(TestConfig("/tmp/agentops-v2-test-dm-" + randString(6)))
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPilot4Agents(ModeWait)

	// Login via TOTP as indra
	req := httptest.NewRequest("POST", "/api/v2/web/auth/totp", strings.NewReader(`{"code":"123456"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("login status %d; want 200", w.Code)
	}

	// Extract session cookie
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "agentops_v2_session" {
			cookie = c
			break
		}
	}
	if cookie == nil {
		t.Fatal("session cookie not set after login")
	}

	return h, cookie
}

func randString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return strings.ReplaceAll(strings.ReplaceAll(string(b), "+", ""), "/", "")
}
