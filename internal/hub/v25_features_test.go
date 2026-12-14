package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupV25TestHub(t *testing.T, fileRoot string) (*Hub, *httptest.Server, *http.Cookie, *http.Client) {
	t.Helper()
	cfg := TestConfig(t.TempDir())
	cfg.FileRoot = fileRoot
	cfg.FilePreviewMaxBytes = 4096
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPilot4Agents(ModeWait)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	client := &http.Client{Timeout: 5 * time.Second}
	cookie, _ := loginWebSession(t, client, srv.URL, false)
	return h, srv, cookie, client
}

func TestFiles_IndexPreviewWhitelistTraversalSymlinkSecret(t *testing.T) {
	root := t.TempDir()
	write := func(name string, content []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), content, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("catatan.md", []byte("# Halo\nIsi aman"))
	write("evil.html", []byte(`<script>alert('x')</script><b>hi</b>`))
	write("gambar.svg", []byte(`<svg onload="alert(1)"></svg>`))
	write(".env", []byte("SECRET=1"))
	write("api_token.txt", []byte("tok-rahasia"))
	write("rahasia_secret.json", []byte(`{"x":1}`))
	write("kunci.pem", []byte("pem"))
	write("besar.txt", []byte(strings.Repeat("a", 5000)))

	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "luar.md")
	if err := os.WriteFile(outsideFile, []byte("di luar root"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "link-luar.md")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	_, srv, cookie, client := setupV25TestHub(t, root)
	auth := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	// Session cookie is mandatory.
	respNoSess, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/files", "", nil, nil)
	if respNoSess.StatusCode != http.StatusUnauthorized {
		t.Fatalf("files without session: got %d want 401", respNoSess.StatusCode)
	}

	respIdx, rawIdx := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/files", "", nil, auth)
	if respIdx.StatusCode != http.StatusOK {
		t.Fatalf("files index: %d %s", respIdx.StatusCode, rawIdx)
	}
	var idx struct {
		OK   bool `json:"ok"`
		Data struct {
			RootConfigured bool        `json:"root_configured"`
			Files          []FileEntry `json:"files"`
			Count          int         `json:"count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawIdx, &idx); err != nil {
		t.Fatalf("unmarshal index: %v", err)
	}
	if !idx.Data.RootConfigured {
		t.Fatalf("expected root_configured=true")
	}
	got := map[string]bool{}
	for _, f := range idx.Data.Files {
		got[f.Path] = true
	}
	for _, want := range []string{"catatan.md", "evil.html", "besar.txt"} {
		if !got[want] {
			t.Errorf("index missing safe file %q: %+v", want, idx.Data.Files)
		}
	}
	for _, blocked := range []string{
		".env", "api_token.txt", "rahasia_secret.json", "kunci.pem", "gambar.svg", "link-luar.md",
	} {
		if got[blocked] {
			t.Errorf("index leaked blocked file %q", blocked)
		}
	}

	// HTML preview: text/plain + escaped, never executable.
	respHTML, rawHTML := doReq(t, client, http.MethodGet,
		srv.URL+"/api/v2/web/files/preview?path="+url.QueryEscape("evil.html"), "", nil, auth)
	if respHTML.StatusCode != http.StatusOK {
		t.Fatalf("preview html: %d %s", respHTML.StatusCode, rawHTML)
	}
	if ct := respHTML.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("preview content-type = %q, want text/plain", ct)
	}
	body := string(rawHTML)
	if strings.Contains(body, "<script>") {
		t.Fatalf("raw HTML was not escaped: %s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("expected escaped HTML entities, got %s", body)
	}
	if got := respHTML.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}

	// Path traversal rejected.
	respTrav, _ := doReq(t, client, http.MethodGet,
		srv.URL+"/api/v2/web/files/preview?path="+url.QueryEscape("../../etc/passwd"), "", nil, auth)
	if respTrav.StatusCode != http.StatusBadRequest {
		t.Errorf("traversal status = %d, want 400", respTrav.StatusCode)
	}

	// Symlink escaping the root rejected.
	respLink, _ := doReq(t, client, http.MethodGet,
		srv.URL+"/api/v2/web/files/preview?path=link-luar.md", "", nil, auth)
	if respLink.StatusCode != http.StatusForbidden {
		t.Errorf("escaping symlink status = %d, want 403", respLink.StatusCode)
	}

	// Credential names rejected.
	for _, secret := range []string{".env", "api_token.txt", "kunci.pem"} {
		respSec, _ := doReq(t, client, http.MethodGet,
			srv.URL+"/api/v2/web/files/preview?path="+url.QueryEscape(secret), "", nil, auth)
		if respSec.StatusCode != http.StatusForbidden {
			t.Errorf("secret %q status = %d, want 403", secret, respSec.StatusCode)
		}
	}

	// Oversized preview rejected.
	respBig, _ := doReq(t, client, http.MethodGet,
		srv.URL+"/api/v2/web/files/preview?path=besar.txt", "", nil, auth)
	if respBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize status = %d, want 413", respBig.StatusCode)
	}

	// Unknown extension rejected.
	write("biner.bin", []byte("bin"))
	respBin, _ := doReq(t, client, http.MethodGet,
		srv.URL+"/api/v2/web/files/preview?path=biner.bin", "", nil, auth)
	if respBin.StatusCode != http.StatusForbidden {
		t.Errorf("non-whitelisted extension status = %d, want 403", respBin.StatusCode)
	}
}

func TestFiles_EmptyRootIsSafe(t *testing.T) {
	_, srv, cookie, client := setupV25TestHub(t, "")
	auth := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	respIdx, rawIdx := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/files", "", nil, auth)
	if respIdx.StatusCode != http.StatusOK {
		t.Fatalf("empty root index: %d %s", respIdx.StatusCode, rawIdx)
	}
	var idx struct {
		Data struct {
			RootConfigured bool        `json:"root_configured"`
			Files          []FileEntry `json:"files"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawIdx, &idx); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if idx.Data.RootConfigured || len(idx.Data.Files) != 0 {
		t.Fatalf("empty root must be safe empty, got %+v", idx.Data)
	}

	respPrev, _ := doReq(t, client, http.MethodGet,
		srv.URL+"/api/v2/web/files/preview?path=catatan.md", "", nil, auth)
	if respPrev.StatusCode != http.StatusForbidden {
		t.Fatalf("preview with unset root = %d, want 403", respPrev.StatusCode)
	}
}

func TestCalendar_WIBPersistenceRestartAndDelete(t *testing.T) {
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
	hdr := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value, "X-AgentOps-CSRF": "1"}
	cookieOnly := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	// Writes require CSRF.
	respNoCSRF, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/calendar/events", "", calendarEventReq{
		Title: "Rapat tanpa csrf", StartAt: "2026-12-15T09:00",
	}, cookieOnly)
	if respNoCSRF.StatusCode != http.StatusForbidden {
		t.Fatalf("calendar POST without CSRF = %d, want 403", respNoCSRF.StatusCode)
	}

	respCreate, rawCreate := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/calendar/events", "", calendarEventReq{
		Title:   "Rapat pilot v2.5",
		Notes:   "bahas file dan kalender",
		StartAt: "2026-12-15T09:00",
		EndAt:   "2026-12-15T10:30",
	}, hdr)
	if respCreate.StatusCode != http.StatusOK {
		t.Fatalf("calendar create: %d %s", respCreate.StatusCode, rawCreate)
	}
	var created struct {
		OK   bool              `json:"ok"`
		Data CalendarEventView `json:"data"`
	}
	if err := json.Unmarshal(rawCreate, &created); err != nil {
		t.Fatalf("unmarshal create: %v", err)
	}
	ev := created.Data
	if ev.ID == "" || ev.Title != "Rapat pilot v2.5" {
		t.Fatalf("unexpected created event: %+v", ev)
	}
	if ev.Timezone != "Asia/Jakarta" {
		t.Errorf("timezone = %q, want Asia/Jakarta", ev.Timezone)
	}
	if ev.StartWIB != "2026-12-15 09:00 WIB" {
		t.Errorf("start_wib = %q, want 2026-12-15 09:00 WIB", ev.StartWIB)
	}
	if ev.EndWIB != "2026-12-15 10:30 WIB" {
		t.Errorf("end_wib = %q, want 2026-12-15 10:30 WIB", ev.EndWIB)
	}
	if got := ev.StartAt.UTC(); got.Hour() != 2 || got.Minute() != 0 {
		t.Errorf("start_at UTC = %s, want 02:00Z (09:00 WIB)", got.Format(time.RFC3339))
	}

	// List requires session.
	respNoSess, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/calendar/events", "", nil, nil)
	if respNoSess.StatusCode != http.StatusUnauthorized {
		t.Fatalf("calendar GET without session = %d, want 401", respNoSess.StatusCode)
	}

	// Survives restart (same data dir).
	srv.Close()
	h2, err := NewHub(TestConfig(dir))
	if err != nil {
		t.Fatalf("reopen Hub: %v", err)
	}
	srv2 := httptest.NewServer(h2)
	t.Cleanup(srv2.Close)
	client2 := &http.Client{Timeout: 5 * time.Second}
	cookie2, _ := loginWebSession(t, client2, srv2.URL, false)
	respList, rawList := doReq(t, client2, http.MethodGet, srv2.URL+"/api/v2/web/calendar/events", "", nil,
		map[string]string{"Cookie": cookie2.Name + "=" + cookie2.Value})
	if respList.StatusCode != http.StatusOK {
		t.Fatalf("calendar list after restart: %d %s", respList.StatusCode, rawList)
	}
	var listed struct {
		Data struct {
			Events []CalendarEventView `json:"events"`
			Count  int                 `json:"count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawList, &listed); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if listed.Data.Count != 1 || len(listed.Data.Events) != 1 || listed.Data.Events[0].ID != ev.ID {
		t.Fatalf("calendar event lost after restart: %+v", listed.Data)
	}
	if listed.Data.Events[0].StartWIB != "2026-12-15 09:00 WIB" {
		t.Errorf("WIB rendering after restart = %q", listed.Data.Events[0].StartWIB)
	}

	// Delete requires CSRF, then removes.
	respDelNoCSRF, _ := doReq(t, client2, http.MethodDelete,
		srv2.URL+"/api/v2/web/calendar/events?id="+url.QueryEscape(ev.ID), "", nil,
		map[string]string{"Cookie": cookie2.Name + "=" + cookie2.Value})
	if respDelNoCSRF.StatusCode != http.StatusForbidden {
		t.Fatalf("calendar DELETE without CSRF = %d, want 403", respDelNoCSRF.StatusCode)
	}
	respDel, rawDel := doReq(t, client2, http.MethodDelete,
		srv2.URL+"/api/v2/web/calendar/events?id="+url.QueryEscape(ev.ID), "", nil,
		map[string]string{"Cookie": cookie2.Name + "=" + cookie2.Value, "X-AgentOps-CSRF": "1"})
	if respDel.StatusCode != http.StatusOK {
		t.Fatalf("calendar delete: %d %s", respDel.StatusCode, rawDel)
	}
	respList2, rawList2 := doReq(t, client2, http.MethodGet, srv2.URL+"/api/v2/web/calendar/events", "", nil,
		map[string]string{"Cookie": cookie2.Name + "=" + cookie2.Value})
	if respList2.StatusCode != http.StatusOK {
		t.Fatalf("calendar list after delete: %d", respList2.StatusCode)
	}
	var listed2 struct {
		Data struct {
			Count int `json:"count"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rawList2, &listed2)
	if listed2.Data.Count != 0 {
		t.Fatalf("expected 0 calendar events after delete, got %d", listed2.Data.Count)
	}
}

func TestSearch_FindsDraftMessageFileAndAudit(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "laporan-alpha.md"), []byte("# alpha"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	_, srv, cookie, client := setupV25TestHub(t, root)
	hdr := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value, "X-AgentOps-CSRF": "1"}
	auth := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	respDraft, rawDraft := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", captainSendReq{
		Body: "/tugas siapkan alpha untuk pilot",
	}, hdr)
	if respDraft.StatusCode != http.StatusOK {
		t.Fatalf("draft create: %d %s", respDraft.StatusCode, rawDraft)
	}
	respMsg, rawMsg := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/dm/send", "", dmSendReq{
		AgentID: "arlo", Body: "halo alpha cek laporan",
	}, hdr)
	if respMsg.StatusCode != http.StatusOK {
		t.Fatalf("message create: %d %s", respMsg.StatusCode, rawMsg)
	}

	respNoSess, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/search?q=alpha", "", nil, nil)
	if respNoSess.StatusCode != http.StatusUnauthorized {
		t.Fatalf("search without session = %d, want 401", respNoSess.StatusCode)
	}
	respEmpty, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/search?q=", "", nil, auth)
	if respEmpty.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty search = %d, want 400", respEmpty.StatusCode)
	}

	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/search?q=alpha&limit=20", "", nil, auth)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("search: %d %s", resp.StatusCode, raw)
	}
	var parsed struct {
		OK   bool       `json:"ok"`
		Data SearchData `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal search: %v", err)
	}
	if parsed.Data.Counts["draft"] < 1 {
		t.Errorf("search did not find draft: %+v", parsed.Data.Counts)
	}
	if parsed.Data.Counts["message"] < 1 {
		t.Errorf("search did not find message: %+v", parsed.Data.Counts)
	}
	if parsed.Data.Counts["file"] < 1 {
		t.Errorf("search did not find file name: %+v", parsed.Data.Counts)
	}
	found := map[string]bool{}
	for _, res := range parsed.Data.Results {
		found[res.Type] = true
	}
	for _, want := range []string{"draft", "message", "file"} {
		if !found[want] {
			t.Errorf("search results missing type %q: %+v", want, parsed.Data.Results)
		}
	}
	if parsed.Data.Limit != 20 {
		t.Errorf("limit = %d, want 20", parsed.Data.Limit)
	}
}

func TestDailyReport_CountsOnlyFromWIBDay(t *testing.T) {
	_, srv, cookie, client := setupV25TestHub(t, "")
	hdr := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value, "X-AgentOps-CSRF": "1"}
	auth := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}

	secretBody := "isi-rahasia-harian-jangan-bocor"
	if resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", captainSendReq{
		Body:     "halo @arlo " + secretBody,
		Mentions: []string{"arlo"},
	}, hdr); resp.StatusCode != http.StatusOK {
		t.Fatalf("captain send: %d %s", resp.StatusCode, raw)
	}
	if resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/dm/send", "", dmSendReq{
		AgentID: "arlo", Body: "/tugas cek " + secretBody,
	}, hdr); resp.StatusCode != http.StatusOK {
		t.Fatalf("dm send: %d %s", resp.StatusCode, raw)
	}
	if resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals", "", map[string]string{
		"title": "Persetujuan harian", "risk": "rendah",
	}, hdr); resp.StatusCode != http.StatusOK {
		t.Fatalf("approval create: %d %s", resp.StatusCode, raw)
	}

	today := time.Now().In(wibLocation).Format("2006-01-02")
	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/reports/daily?date="+today, "", nil, auth)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("daily report: %d %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), secretBody) {
		t.Fatalf("daily report leaked message body")
	}
	var parsed struct {
		OK   bool        `json:"ok"`
		Data DailyReport `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal report: %v", err)
	}
	rep := parsed.Data
	if rep.Date != today || rep.Timezone != "Asia/Jakarta" {
		t.Fatalf("unexpected report header: date=%q tz=%q", rep.Date, rep.Timezone)
	}
	if rep.Captain.Messages < 1 {
		t.Errorf("captain messages = %d, want >=1", rep.Captain.Messages)
	}
	if rep.Captain.Drafts < 1 {
		t.Errorf("captain drafts = %d, want >=1", rep.Captain.Drafts)
	}
	if rep.Captain.ApprovalsCreated < 1 {
		t.Errorf("captain approvals_created = %d, want >=1", rep.Captain.ApprovalsCreated)
	}
	var arlo *DailyAgentReport
	for i := range rep.Agents {
		if rep.Agents[i].AgentID == "arlo" {
			arlo = &rep.Agents[i]
		}
	}
	if arlo == nil {
		t.Fatalf("arlo missing from per-agent report")
	}
	if arlo.Deliveries < 1 {
		t.Errorf("arlo deliveries = %d, want >=1", arlo.Deliveries)
	}
	if arlo.Drafts < 1 {
		t.Errorf("arlo drafts = %d, want >=1", arlo.Drafts)
	}

	// Invalid date rejected.
	respBad, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/reports/daily?date=15-12-2026", "", nil, auth)
	if respBad.StatusCode != http.StatusBadRequest {
		t.Errorf("invalid date status = %d, want 400", respBad.StatusCode)
	}
}

func TestPersistence_ExplicitStateFileDraftApprovalCalendar(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "custom-state.json")
	cfg := TestConfig(dir)
	cfg.StateFile = statePath

	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPilot4Agents(ModeWait)
	srv := httptest.NewServer(h)
	client := &http.Client{Timeout: 5 * time.Second}
	cookie, _ := loginWebSession(t, client, srv.URL, false)
	hdr := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value, "X-AgentOps-CSRF": "1"}

	if resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", captainSendReq{
		Body: "/tugas draf persisten state file",
	}, hdr); resp.StatusCode != http.StatusOK {
		t.Fatalf("draft: %d %s", resp.StatusCode, raw)
	}

	respCreate, rawCreate := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals", "", map[string]string{
		"title": "Persetujuan persisten state file", "body": "isi", "risk": "rendah",
	}, hdr)
	if respCreate.StatusCode != http.StatusOK {
		t.Fatalf("approval create: %d %s", respCreate.StatusCode, rawCreate)
	}
	var created struct {
		Data Approval `json:"data"`
	}
	_ = json.Unmarshal(rawCreate, &created)
	ap := created.Data

	if resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals/decide", "", map[string]string{
		"id": ap.ID, "hash": ap.Hash, "decision": "approve", "reason": "uji restart",
	}, hdr); resp.StatusCode != http.StatusOK {
		t.Fatalf("approval decide: %d %s", resp.StatusCode, raw)
	}

	respCal, rawCal := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/calendar/events", "", calendarEventReq{
		Title: "Kalender persisten", StartAt: "2026-12-16T08:00",
	}, hdr)
	if respCal.StatusCode != http.StatusOK {
		t.Fatalf("calendar create: %d %s", respCal.StatusCode, rawCal)
	}

	srv.Close()
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("explicit state file not written: %v", err)
	}

	h2, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("reopen Hub: %v", err)
	}
	h2.mu.Lock()
	draftCount := len(h2.taskDrafts)
	approvalCount := len(h2.approvals)
	orderLen := len(h2.approvalOrder)
	calCount := len(h2.calendarEvents)
	var restored *Approval
	if a := h2.approvals[ap.ID]; a != nil {
		cp := *a
		restored = &cp
	}
	h2.mu.Unlock()

	if draftCount != 1 {
		t.Errorf("drafts after restart = %d, want 1", draftCount)
	}
	if approvalCount != 1 || orderLen != 1 {
		t.Errorf("approvals=%d approval_order=%d after restart, want 1/1", approvalCount, orderLen)
	}
	if calCount != 1 {
		t.Errorf("calendar events after restart = %d, want 1", calCount)
	}
	if restored == nil || restored.Status != ApprovalApproved || restored.DecidedBy != "indra" {
		t.Errorf("approval decision not restored: %+v", restored)
	}
	if err := VerifyAuditChain(h2.AuditEvents()); err != nil {
		t.Fatalf("audit chain invalid after restart: %v", err)
	}
}

func TestPersistence_StateFileWithoutDataDirSurvivesRestart(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "only-state.json")
	cfg := TestConfig("")
	cfg.DataDir = ""
	cfg.StateFile = statePath

	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPilot4Agents(ModeWait)
	srv := httptest.NewServer(h)
	client := &http.Client{Timeout: 5 * time.Second}
	cookie, _ := loginWebSession(t, client, srv.URL, false)
	hdr := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value, "X-AgentOps-CSRF": "1"}

	if resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", captainSendReq{
		Body: "/tugas draf tanpa data-dir",
	}, hdr); resp.StatusCode != http.StatusOK {
		t.Fatalf("draft: %d %s", resp.StatusCode, raw)
	}
	respCreate, rawCreate := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/approvals", "", map[string]string{
		"title": "Persetujuan tanpa data-dir", "body": "isi", "risk": "rendah",
	}, hdr)
	if respCreate.StatusCode != http.StatusOK {
		t.Fatalf("approval create: %d %s", respCreate.StatusCode, rawCreate)
	}
	var created struct {
		Data Approval `json:"data"`
	}
	_ = json.Unmarshal(rawCreate, &created)
	ap := created.Data

	if resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/calendar/events", "", calendarEventReq{
		Title: "Kalender tanpa data-dir", StartAt: "2026-12-17T07:00",
	}, hdr); resp.StatusCode != http.StatusOK {
		t.Fatalf("calendar create: %d %s", resp.StatusCode, raw)
	}
	srv.Close()

	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("state file not written without data-dir: %v", err)
	}

	h2, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("reopen Hub: %v", err)
	}
	h2.mu.Lock()
	draftCount := len(h2.taskDrafts)
	approvalCount := len(h2.approvals)
	calCount := len(h2.calendarEvents)
	_, approvalExists := h2.approvals[ap.ID]
	h2.mu.Unlock()

	if draftCount != 1 {
		t.Errorf("drafts after restart = %d, want 1", draftCount)
	}
	if approvalCount != 1 || !approvalExists {
		t.Errorf("approval %q not restored (count=%d)", ap.ID, approvalCount)
	}
	if calCount != 1 {
		t.Errorf("calendar events after restart = %d, want 1", calCount)
	}
	if err := VerifyAuditChain(h2.AuditEvents()); err != nil {
		t.Fatalf("audit chain invalid after restart without data-dir: %v", err)
	}
	if n := len(h2.AuditEvents()); n == 0 {
		t.Errorf("audit events not persisted alongside explicit state file")
	}
}

func TestUIEmbed_V25PanelsAndSafeText(t *testing.T) {
	_, srv, _, client := setupV25TestHub(t, "")
	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/", "", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("root status = %d", resp.StatusCode)
	}
	htmlStr := string(raw)
	for _, want := range []string{
		"AGENTOPS V2.6",
		"panel-files",
		"panel-calendar",
		"panel-search",
		"panel-report",
		"panel-rollout",
		"panel-warm",
		"panel-backup",
		"panel-audit-export",
		"4 agen inti sudah aktif nyata",
		"file-preview",
		"calendar-start",
		"search-input",
		"report-date",
		"Asia/Jakarta",
		"WIB",
	} {
		if !strings.Contains(htmlStr, want) {
			t.Errorf("UI missing %q", want)
		}
	}
	// File preview must assign textContent (never innerHTML) so disk HTML/SVG
	// cannot execute in the browser.
	if !strings.Contains(htmlStr, "pre.textContent = text;") {
		t.Errorf("file preview does not render via textContent")
	}
}

func TestSSE_HeartbeatAndLastEventIDHeaderReplay(t *testing.T) {
	cfg := TestConfig(t.TempDir())
	cfg.SSEHeartbeatPeriod = 50 * time.Millisecond
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPilot4Agents(ModeWait)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	client := &http.Client{Timeout: 5 * time.Second}
	cookie, _ := loginWebSession(t, client, srv.URL, false)

	// Create an event before connecting (seq 1).
	respSend, rawSend := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", captainSendReq{
		Body: "halo @arlo replay header",
	}, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value, "X-AgentOps-CSRF": "1"})
	if respSend.StatusCode != http.StatusOK {
		t.Fatalf("captain send: %d %s", respSend.StatusCode, rawSend)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v2/web/events/stream", nil)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Last-Event-ID", "0") // header form must replay seq 1
	req.AddCookie(cookie)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("sse connect: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sse status = %d", resp.StatusCode)
	}

	reader := bufio.NewReader(resp.Body)
	sawReplay := false
	sawHeartbeat := false
	deadline := time.Now().Add(3 * time.Second)
	for !sawReplay || !sawHeartbeat {
		if time.Now().After(deadline) {
			t.Fatalf("timeout: replay=%v heartbeat=%v", sawReplay, sawHeartbeat)
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read sse line: %v (replay=%v heartbeat=%v)", err, sawReplay, sawHeartbeat)
		}
		if strings.HasPrefix(line, "event: message.created") {
			sawReplay = true
		}
		if strings.Contains(line, "heartbeat") {
			sawHeartbeat = true
		}
	}
}
