package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func setupBoardApprovalTestHub(t *testing.T) (*Hub, *httptest.Server, *http.Cookie) {
	t.Helper()
	cfg := TestConfig(t.TempDir())
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPilot4Agents(ModeWait)
	h.RegisterToken("tok-agt-arlo", ScopeAgent, "arlo")
	h.RegisterToken("tok-admin", ScopeAdmin, "admin_laptop")

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	client := &http.Client{Timeout: 5 * time.Second}
	cookie, _ := loginWebSession(t, client, srv.URL, false)
	return h, srv, cookie
}

func TestBoard_LoadsDraftsThreadsAndDeliveryCounts(t *testing.T) {
	_, srv, cookie := setupBoardApprovalTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	// Unauthenticated rejected 401
	respUnauth, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/board", "", nil, nil)
	if respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without session, got %d", respUnauth.StatusCode)
	}

	hdr := map[string]string{
		"Cookie":          cookie.Name + "=" + cookie.Value,
		"X-AgentOps-CSRF": "1",
	}

	// Create /tugas drafts via captain/send and dm/send
	respD1, rawD1 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", captainSendReq{
		Body: "/tugas siapkan papan v2.4",
	}, hdr)
	if respD1.StatusCode != http.StatusOK {
		t.Fatalf("captain draft failed: %d %s", respD1.StatusCode, rawD1)
	}

	respD2, rawD2 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/dm/send", "", dmSendReq{
		AgentID: "arlo",
		Body:    "/tugas cek inbox arlo",
	}, hdr)
	if respD2.StatusCode != http.StatusOK {
		t.Fatalf("dm draft failed: %d %s", respD2.StatusCode, rawD2)
	}

	// Send real messages creating queued deliveries
	respM1, rawM1 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", captainSendReq{
		Body:     "halo @arlo cek status",
		Mentions: []string{"arlo"},
	}, hdr)
	if respM1.StatusCode != http.StatusOK {
		t.Fatalf("captain send failed: %d %s", respM1.StatusCode, rawM1)
	}

	respM2, rawM2 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/dm/send", "", dmSendReq{
		AgentID: "grey",
		Body:    "halo grey",
	}, hdr)
	if respM2.StatusCode != http.StatusOK {
		t.Fatalf("dm send failed: %d %s", respM2.StatusCode, rawM2)
	}

	// Fetch board
	respBoard, rawBoard := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/board", "", nil, map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value,
	})
	if respBoard.StatusCode != http.StatusOK {
		t.Fatalf("board failed: %d %s", respBoard.StatusCode, rawBoard)
	}

	var parsed struct {
		OK   bool      `json:"ok"`
		Data BoardData `json:"data"`
	}
	if err := json.Unmarshal(rawBoard, &parsed); err != nil {
		t.Fatalf("unmarshal board: %v", err)
	}
	if !parsed.OK {
		t.Fatalf("expected ok=true")
	}
	if len(parsed.Data.Drafts) != 2 {
		t.Fatalf("expected 2 drafts on board, got %d", len(parsed.Data.Drafts))
	}
	if len(parsed.Data.Threads) < 3 {
		t.Fatalf("expected at least 3 threads (thr_captain, dm_arlo, dm_grey), got %d", len(parsed.Data.Threads))
	}
	foundCaptain := false
	for _, th := range parsed.Data.Threads {
		if th.LastMessageAt.IsZero() {
			t.Errorf("thread %s missing last_message_at", th.ThreadID)
		}
		if th.ThreadID == "thr_captain" {
			foundCaptain = true
			if th.MessageCount != 1 {
				t.Errorf("expected thr_captain message_count=1, got %d", th.MessageCount)
			}
		}
	}
	if !foundCaptain {
		t.Errorf("thr_captain not found in board threads")
	}
	if parsed.Data.Deliveries[string(DeliveryQueued)] != 2 {
		t.Errorf("expected 2 queued deliveries, got %d (%+v)", parsed.Data.Deliveries[string(DeliveryQueued)], parsed.Data.Deliveries)
	}
}

func TestInbox_ArloAndUnknownAgent404(t *testing.T) {
	_, srv, cookie := setupBoardApprovalTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	// Unauthenticated -> 401
	respUnauth, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/inbox?agent_id=arlo", "", nil, nil)
	if respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without session, got %d", respUnauth.StatusCode)
	}

	// Unknown agent -> 404
	resp404, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/inbox?agent_id=tidak_dikenal", "", nil, map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value,
	})
	if resp404.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown agent, got %d", resp404.StatusCode)
	}

	hdr := map[string]string{
		"Cookie":          cookie.Name + "=" + cookie.Value,
		"X-AgentOps-CSRF": "1",
	}

	// Send 1st message -> lease & ack replied
	_, raw1 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/dm/send", "", dmSendReq{
		AgentID: "arlo",
		Body:    "pesan pertama untuk arlo",
	}, hdr)
	var m1 struct {
		MessageID string `json:"message_id"`
	}
	_ = json.Unmarshal(raw1, &m1)

	// Send 2nd message -> lease & ack received
	_, raw2 := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", captainSendReq{
		Body:     "pesan kedua @arlo",
		Mentions: []string{"arlo"},
	}, hdr)
	var m2 struct {
		MessageID string `json:"message_id"`
	}
	_ = json.Unmarshal(raw2, &m2)

	// Lease both via agent inbox API and ack them
	respPoll, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/inbox?lease=1", "tok-agt-arlo", nil, nil)
	if respPoll.StatusCode != http.StatusOK {
		t.Fatalf("agent inbox lease failed: %d", respPoll.StatusCode)
	}
	respAck1, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages/"+m1.MessageID+"/ack", "tok-agt-arlo", ackReq{State: "replied"}, nil)
	if respAck1.StatusCode != http.StatusOK {
		t.Fatalf("ack replied failed: %d", respAck1.StatusCode)
	}
	respAck2, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages/"+m2.MessageID+"/ack", "tok-agt-arlo", ackReq{State: "received"}, nil)
	if respAck2.StatusCode != http.StatusOK {
		t.Fatalf("ack received failed: %d", respAck2.StatusCode)
	}

	// Send 3rd message -> stays queued
	_, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/dm/send", "", dmSendReq{
		AgentID: "arlo",
		Body:    "pesan ketiga masih antre",
	}, hdr)

	// Query web inbox for arlo
	respInbox, rawInbox := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/inbox?agent_id=arlo", "", nil, map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value,
	})
	if respInbox.StatusCode != http.StatusOK {
		t.Fatalf("web inbox failed: %d %s", respInbox.StatusCode, rawInbox)
	}

	var parsed struct {
		OK   bool `json:"ok"`
		Data struct {
			AgentID string         `json:"agent_id"`
			Items   []WebInboxItem `json:"items"`
			Counts  map[string]int `json:"counts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawInbox, &parsed); err != nil {
		t.Fatalf("unmarshal inbox: %v", err)
	}
	if parsed.Data.AgentID != "arlo" {
		t.Fatalf("expected agent_id=arlo, got %s", parsed.Data.AgentID)
	}
	if len(parsed.Data.Items) != 3 {
		t.Fatalf("expected 3 inbox items for arlo, got %d", len(parsed.Data.Items))
	}
	if parsed.Data.Counts["queued"] != 1 || parsed.Data.Counts["received"] != 1 || parsed.Data.Counts["replied"] != 1 {
		t.Fatalf("unexpected inbox counts: %+v", parsed.Data.Counts)
	}
	for _, it := range parsed.Data.Items {
		if it.Message == nil || it.Message.Body == "" {
			t.Errorf("expected message summary on delivery %s", it.ID)
		}
	}
}

func TestApproval_CreateApproveHashMatchWrongHashAndSingleUse409(t *testing.T) {
	_, srv, cookie := setupBoardApprovalTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	// Unauthenticated -> 401
	respUnauth, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/approvals", "", nil, nil)
	if respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without session, got %d", respUnauth.StatusCode)
	}

	// Missing CSRF -> 403
	respNoCSRF, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals", "", map[string]string{
		"title": "Tanpa CSRF",
		"risk":  "rendah",
	}, map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value,
	})
	if respNoCSRF.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", respNoCSRF.StatusCode)
	}

	hdr := map[string]string{
		"Cookie":          cookie.Name + "=" + cookie.Value,
		"X-AgentOps-CSRF": "1",
	}

	// Create approval (risk sedang)
	title := "Restart layanan gateway v2"
	body := "systemctl restart agentops-gateway"
	risk := "sedang"
	respCreate, rawCreate := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals", "", map[string]string{
		"title": title,
		"body":  body,
		"risk":  risk,
	}, hdr)
	if respCreate.StatusCode != http.StatusOK {
		t.Fatalf("create approval failed: %d %s", respCreate.StatusCode, rawCreate)
	}

	var created struct {
		OK   bool     `json:"ok"`
		Data Approval `json:"data"`
	}
	if err := json.Unmarshal(rawCreate, &created); err != nil {
		t.Fatalf("unmarshal created approval: %v", err)
	}
	ap := created.Data
	if ap.ID == "" || ap.Status != ApprovalPending || ap.CreatedBy != "indra" || ap.Risk != RiskSedang {
		t.Fatalf("unexpected created approval: %+v", ap)
	}
	expectedSum := sha256.Sum256([]byte(title + "\n" + body + "\n" + risk))
	expectedHash := hex.EncodeToString(expectedSum[:])
	if ap.Hash != expectedHash {
		t.Fatalf("hash mismatch: got %s want %s", ap.Hash, expectedHash)
	}
	ttl := ap.ExpiresAt.Sub(ap.CreatedAt)
	if ttl < 29*time.Minute || ttl > 31*time.Minute {
		t.Fatalf("expected expires_at +30m, got %v", ttl)
	}

	// List approvals
	respList, rawList := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/approvals", "", nil, map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value,
	})
	if respList.StatusCode != http.StatusOK {
		t.Fatalf("list approvals failed: %d %s", respList.StatusCode, rawList)
	}
	var listed struct {
		OK   bool       `json:"ok"`
		Data []Approval `json:"data"`
	}
	_ = json.Unmarshal(rawList, &listed)
	if len(listed.Data) != 1 || listed.Data[0].ID != ap.ID {
		t.Fatalf("expected created approval in list, got %+v", listed.Data)
	}

	// Wrong hash rejected
	respWrongHash, rawWrongHash := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals/decide", "", map[string]string{
		"id":       ap.ID,
		"hash":     strings.Repeat("0", 64),
		"decision": "approve",
	}, hdr)
	if respWrongHash.StatusCode == http.StatusOK || respWrongHash.StatusCode < 400 {
		t.Fatalf("expected wrong hash to be rejected, got %d %s", respWrongHash.StatusCode, rawWrongHash)
	}

	// Matching hash approve succeeds
	respApprove, rawApprove := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals/decide", "", map[string]string{
		"id":       ap.ID,
		"hash":     ap.Hash,
		"decision": "approve",
		"reason":   "aman untuk pilot",
	}, hdr)
	if respApprove.StatusCode != http.StatusOK {
		t.Fatalf("approve with matching hash failed: %d %s", respApprove.StatusCode, rawApprove)
	}
	var approved struct {
		OK   bool     `json:"ok"`
		Data Approval `json:"data"`
	}
	_ = json.Unmarshal(rawApprove, &approved)
	if approved.Data.Status != ApprovalApproved || approved.Data.DecidedBy != "indra" {
		t.Fatalf("expected approved status, got %+v", approved.Data)
	}

	// Second decision (single-use) -> 409 Conflict
	respSecond, rawSecond := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals/decide", "", map[string]string{
		"id":       ap.ID,
		"hash":     ap.Hash,
		"decision": "reject",
	}, hdr)
	if respSecond.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on second decision, got %d %s", respSecond.StatusCode, rawSecond)
	}
}

func TestApproval_SensitifRejected403(t *testing.T) {
	h, srv, cookie := setupBoardApprovalTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	hdr := map[string]string{
		"Cookie":          cookie.Name + "=" + cookie.Value,
		"X-AgentOps-CSRF": "1",
	}

	respSens, rawSens := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals", "", map[string]string{
		"title": "Putar kunci produksi",
		"body":  "akses kredensial prod",
		"risk":  "sensitif",
	}, hdr)
	if respSens.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for risk sensitif, got %d %s", respSens.StatusCode, rawSens)
	}

	h.mu.Lock()
	count := len(h.approvals)
	h.mu.Unlock()
	if count != 0 {
		t.Fatalf("sensitif approval should not be stored, got %d", count)
	}
}

func TestApproval_ExpiredRejected410AndStatusExpired(t *testing.T) {
	h, srv, cookie := setupBoardApprovalTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	hdr := map[string]string{
		"Cookie":          cookie.Name + "=" + cookie.Value,
		"X-AgentOps-CSRF": "1",
	}

	respCreate, rawCreate := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals", "", map[string]string{
		"title": "Uji kedaluwarsa",
		"body":  "aksi sementara",
		"risk":  "rendah",
	}, hdr)
	if respCreate.StatusCode != http.StatusOK {
		t.Fatalf("create failed: %d %s", respCreate.StatusCode, rawCreate)
	}
	var created struct {
		Data Approval `json:"data"`
	}
	_ = json.Unmarshal(rawCreate, &created)
	ap := created.Data

	// Force expiration past 30 minutes
	h.mu.Lock()
	h.approvals[ap.ID].ExpiresAt = time.Now().UTC().Add(-1 * time.Minute)
	h.mu.Unlock()

	respDecide, rawDecide := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals/decide", "", map[string]string{
		"id":       ap.ID,
		"hash":     ap.Hash,
		"decision": "approve",
	}, hdr)
	if respDecide.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone for expired approval, got %d %s", respDecide.StatusCode, rawDecide)
	}

	// Verify status is now expired in GET /api/v2/web/approvals
	respList, rawList := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/approvals", "", nil, map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value,
	})
	if respList.StatusCode != http.StatusOK {
		t.Fatalf("list failed: %d", respList.StatusCode)
	}
	var listed struct {
		Data []Approval `json:"data"`
	}
	_ = json.Unmarshal(rawList, &listed)
	if len(listed.Data) != 1 || listed.Data[0].Status != ApprovalExpired {
		t.Fatalf("expected status expired, got %+v", listed.Data)
	}
}

func TestWebAgentControl_SettingsPathModeAndPause(t *testing.T) {
	h, srv, cookie := setupBoardApprovalTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	hdr := map[string]string{
		"Cookie":          cookie.Name + "=" + cookie.Value,
		"X-AgentOps-CSRF": "1",
	}

	// Change path-mode via web endpoint
	respPM, rawPM := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/agents/arlo/path-mode", "", pathModeReq{
		Mode:   ModeShadow,
		Reason: "uji pengaturan web",
	}, hdr)
	if respPM.StatusCode != http.StatusOK {
		t.Fatalf("web path-mode failed: %d %s", respPM.StatusCode, rawPM)
	}

	// Pause via web endpoint
	respPause, rawPause := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/agents/arlo/pause", "", pauseReq{
		Paused: true,
		Reason: "jeda sementara",
	}, hdr)
	if respPause.StatusCode != http.StatusOK {
		t.Fatalf("web pause failed: %d %s", respPause.StatusCode, rawPause)
	}

	snap := h.Snapshot()
	if snap.AgentPathModes["arlo"] != ModeShadow {
		t.Fatalf("expected arlo path_mode=shadow, got %s", snap.AgentPathModes["arlo"])
	}
	h.mu.Lock()
	paused := h.agents["arlo"].Paused
	h.mu.Unlock()
	if !paused {
		t.Fatalf("expected arlo paused=true")
	}
}

func TestPersistence_DraftsAndApprovalsSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	cfg := TestConfig(dir)
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPilot4Agents(ModeWait)
	srv := httptest.NewServer(h)
	client := &http.Client{Timeout: 5 * time.Second}
	cookie, _ := loginWebSession(t, client, srv.URL, false)

	hdr := map[string]string{
		"Cookie":          cookie.Name + "=" + cookie.Value,
		"X-AgentOps-CSRF": "1",
	}
	_, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", captainSendReq{
		Body: "/tugas draf persisten",
	}, hdr)
	_, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals", "", map[string]string{
		"title": "Persetujuan persisten",
		"risk":  "rendah",
	}, hdr)
	srv.Close()

	h2, err := NewHub(TestConfig(dir))
	if err != nil {
		t.Fatalf("reopen Hub: %v", err)
	}
	h2.mu.Lock()
	draftCount := len(h2.taskDrafts)
	approvalCount := len(h2.approvals)
	h2.mu.Unlock()
	if draftCount != 1 || approvalCount != 1 {
		t.Fatalf("expected 1 draft and 1 approval after restart, got drafts=%d approvals=%d", draftCount, approvalCount)
	}
	if err := VerifyAuditChain(h2.AuditEvents()); err != nil {
		t.Fatalf("audit chain invalid after restart: %v", err)
	}
}

func TestUIEmbed_V24PanelsAndStableSSE(t *testing.T) {
	_, srv, _ := setupBoardApprovalTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/", "", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("root status = %d", resp.StatusCode)
	}
	htmlStr := string(raw)
	if strings.Contains(htmlStr, "belum fase") {
		t.Errorf("UI still contains 'belum fase' placeholder")
	}
	for _, want := range []string{
		"panel-board",
		"panel-inbox",
		"panel-approvals",
		"panel-settings",
		"inbox-agent-select",
		"btn-create-approval",
		"settings-agents-list",
	} {
		if !strings.Contains(htmlStr, want) {
			t.Errorf("UI missing %q", want)
		}
	}
	// Verify onerror does not recreate EventSource
	idx := strings.Index(htmlStr, "sseSource.onerror")
	if idx == -1 {
		t.Fatalf("missing sseSource.onerror handler")
	}
	endIdx := idx + 400
	if endIdx > len(htmlStr) {
		endIdx = len(htmlStr)
	}
	onerrorBlock := htmlStr[idx:endIdx]
	if strings.Contains(onerrorBlock, "new EventSource") || strings.Contains(onerrorBlock, "startSSE(") {
		t.Errorf("sseSource.onerror must not recreate EventSource: %s", onerrorBlock)
	}
}
