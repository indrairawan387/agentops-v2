package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func setupV26TestHub(t *testing.T) (*Hub, *httptest.Server, *http.Cookie) {
	t.Helper()
	cfg := TestConfig(t.TempDir())
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPool12Agents(ModeWait)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	client := &http.Client{Timeout: 5 * time.Second}
	cookie, _ := loginWebSession(t, client, srv.URL, false)
	return h, srv, cookie
}

func v26Headers(cookie *http.Cookie) map[string]string {
	return map[string]string{
		"Cookie":          cookie.Name + "=" + cookie.Value,
		"X-AgentOps-CSRF": "1",
	}
}

func decodeRolloutView(t *testing.T, raw []byte) RolloutView {
	t.Helper()
	var out struct {
		OK   bool        `json:"ok"`
		Data RolloutView `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal rollout: %v (%s)", err, raw)
	}
	if !out.OK {
		t.Fatalf("rollout response not ok: %s", raw)
	}
	return out.Data
}

func TestV26_RolloutRegistryDefaultsAndSession(t *testing.T) {
	_, srv, cookie := setupV26TestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	// Read requires a web session.
	resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/rollout", "", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("rollout without session: got %d want 401", resp.StatusCode)
	}

	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/rollout", "", nil,
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rollout status: %d %s", resp.StatusCode, raw)
	}
	view := decodeRolloutView(t, raw)
	if view.TotalAgents != 12 {
		t.Errorf("total_agents = %d want 12", view.TotalAgents)
	}
	if view.CoreActive != 4 {
		t.Errorf("core_active = %d want 4", view.CoreActive)
	}
	if view.PendingRealRollout != 8 {
		t.Errorf("pending_real_rollout = %d want 8", view.PendingRealRollout)
	}
	if !view.ReadinessOnly || view.ActivatesTokens || view.ActivatesWait {
		t.Errorf("unsafe readiness flags: %+v", view)
	}
	if !strings.Contains(view.Label, "4 aktif nyata") || !strings.Contains(view.Label, "8 agen menunggu") {
		t.Errorf("dishonest rollout label: %q", view.Label)
	}
	if len(view.Q6Groups) != 3 {
		t.Fatalf("q6 groups = %d want 3", len(view.Q6Groups))
	}
	wantOrder := [][]string{
		{"astra", "arka", "lyra"},
		{"rasya", "alva", "orion"},
		{"raven", "zeta"},
	}
	for i, want := range wantOrder {
		if strings.Join(view.Q6Groups[i].Order, ",") != strings.Join(want, ",") {
			t.Errorf("group %d order = %v want %v", i+1, view.Q6Groups[i].Order, want)
		}
	}
	byID := map[string]RolloutState{}
	for _, st := range view.Agents {
		byID[st.AgentID] = st
	}
	if byID["camisado"].Status != RolloutAktif || !byID["camisado"].Core {
		t.Errorf("camisado default = %+v", byID["camisado"])
	}
	if byID["astra"].Status != RolloutBelum || byID["astra"].Core {
		t.Errorf("astra default = %+v", byID["astra"])
	}
}

func TestV26_RolloutChangeIsReadinessOnly(t *testing.T) {
	h, srv, cookie := setupV26TestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	beforeMode := h.agents["astra"].PathMode
	beforeTokens := len(h.tokens)

	// Missing CSRF rejected.
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/rollout/status", "",
		rolloutStatusReq{AgentID: "astra", Status: "bayangan", Reason: "uji"},
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("rollout without CSRF: got %d want 403", resp.StatusCode)
	}

	// TOTP-only session rejected.
	totpCookie, _ := loginWebSession(t, client, srv.URL, true)
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/rollout/status", "",
		rolloutStatusReq{AgentID: "astra", Status: "bayangan", Reason: "uji"},
		v26Headers(totpCookie))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("rollout with TOTP: got %d want 403", resp.StatusCode)
	}

	// Invalid status rejected.
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/rollout/status", "",
		rolloutStatusReq{AgentID: "astra", Status: "nyala", Reason: "uji"}, v26Headers(cookie))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid status: got %d want 400", resp.StatusCode)
	}

	// Unknown agent rejected.
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/rollout/status", "",
		rolloutStatusReq{AgentID: "bukan-agen", Status: "aktif", Reason: "uji"}, v26Headers(cookie))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown agent: got %d want 404", resp.StatusCode)
	}

	// Valid readiness update.
	resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/rollout/status", "",
		rolloutStatusReq{AgentID: "astra", Status: "aktif", Reason: "kesiapan uji"}, v26Headers(cookie))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rollout update: %d %s", resp.StatusCode, raw)
	}
	view := decodeRolloutView(t, raw)
	byID := map[string]RolloutState{}
	for _, st := range view.Agents {
		byID[st.AgentID] = st
	}
	if byID["astra"].Status != RolloutAktif {
		t.Errorf("astra status = %q want aktif", byID["astra"].Status)
	}
	if byID["astra"].RealActive {
		t.Errorf("non-core agent must never be labelled real-active by readiness update")
	}
	if view.CoreActive != 4 || view.PendingRealRollout != 8 {
		t.Errorf("readiness update changed real rollout counts: core=%d pending=%d", view.CoreActive, view.PendingRealRollout)
	}
	if view.ReadinessActive != 1 {
		t.Errorf("readiness_active = %d want 1", view.ReadinessActive)
	}

	// No token, wait, path-mode or presence side effect.
	if h.agents["astra"].PathMode != beforeMode {
		t.Errorf("rollout update changed path mode %q -> %q", beforeMode, h.agents["astra"].PathMode)
	}
	if h.HasActiveWaiter("astra") {
		t.Errorf("rollout update opened a real wait")
	}
	if len(h.tokens) != beforeTokens {
		t.Errorf("rollout update changed token count %d -> %d", beforeTokens, len(h.tokens))
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer tok-chk-astra")
	if _, ok := h.authenticate(req); ok {
		t.Errorf("rollout update activated a checker token")
	}
}

func TestV26_WarmKeepingDefaultOffAndDailyBrake(t *testing.T) {
	h, srv, cookie := setupV26TestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	// Default off, visible via status.
	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/warm-keeping", "", nil,
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("warm status: %d %s", resp.StatusCode, raw)
	}
	var statusOut struct {
		OK   bool            `json:"ok"`
		Data WarmKeepingView `json:"data"`
	}
	if err := json.Unmarshal(raw, &statusOut); err != nil {
		t.Fatal(err)
	}
	if statusOut.Data.Enabled {
		t.Fatalf("warm-keeping must default to off")
	}
	if statusOut.Data.LimitPerAgentPerDay != 40 {
		t.Errorf("limit = %d want 40", statusOut.Data.LimitPerAgentPerDay)
	}
	if len(statusOut.Data.Agents) != 12 {
		t.Errorf("warm agents = %d want 12", len(statusOut.Data.Agents))
	}
	if statusOut.Data.ActivatesAgents {
		t.Errorf("warm-keeping must not activate agents")
	}

	// When off, the brake records nothing and does not wake.
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, wibLocation)
	if ok, used, reason := h.TryWarmKeepWake("astra", now); ok || used != 0 || reason != "warm_keeping_disabled" {
		t.Fatalf("disabled warm wake = ok:%v used:%d reason:%q", ok, used, reason)
	}

	// TOTP cannot flip the switch; CSRF is required for passkey.
	totpCookie, _ := loginWebSession(t, client, srv.URL, true)
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/warm-keeping", "",
		warmKeepingReq{Enabled: true, Reason: "uji"}, v26Headers(totpCookie))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("warm toggle with TOTP: got %d want 403", resp.StatusCode)
	}
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/warm-keeping", "",
		warmKeepingReq{Enabled: true, Reason: "uji"},
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("warm toggle without CSRF: got %d want 403", resp.StatusCode)
	}

	// Enable (readiness switch only).
	resp, raw = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/warm-keeping", "",
		warmKeepingReq{Enabled: true, Reason: "uji kesiapan"}, v26Headers(cookie))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("warm enable: %d %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), `"enabled":true`) {
		t.Fatalf("warm enable response = %s", raw)
	}

	// 40 allowed, 41st blocked, per agent per WIB day.
	for i := 0; i < 40; i++ {
		ok, used, reason := h.TryWarmKeepWake("astra", now)
		if !ok || used != i+1 || reason != "allowed" {
			t.Fatalf("wake %d = ok:%v used:%d reason:%q", i+1, ok, used, reason)
		}
	}
	if ok, used, reason := h.TryWarmKeepWake("astra", now); ok || used != 40 || reason != "daily_limit_reached" {
		t.Fatalf("41st wake = ok:%v used:%d reason:%q", ok, used, reason)
	}
	// Another agent still has its own quota.
	if ok, used, _ := h.TryWarmKeepWake("zeta", now); !ok || used != 1 {
		t.Fatalf("zeta first wake = ok:%v used:%d", ok, used)
	}
	// WIB midnight resets the quota.
	nextDay := now.Add(24 * time.Hour)
	if ok, used, _ := h.TryWarmKeepWake("astra", nextDay); !ok || used != 1 {
		t.Fatalf("wake after WIB reset = ok:%v used:%d", ok, used)
	}

	// No real wake side effects.
	if h.HasActiveWaiter("astra") || h.HasActiveWaiter("zeta") {
		t.Errorf("warm-keeping created a real waiter")
	}
	v := h.WarmKeepingView(nextDay)
	if v.TotalWakesToday == 0 {
		t.Errorf("warm status should show wake counts")
	}
	if v.CostNote == "" {
		t.Errorf("warm status should explain cost")
	}
}

func TestV26_WarmKeepingPersists(t *testing.T) {
	dir := t.TempDir()
	cfg := TestConfig(dir)
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.SetWarmKeeping(true, "indra", "persist"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 2, 3, 9, 0, 0, 0, wibLocation)
	for i := 0; i < 5; i++ {
		if ok, _, _ := h.TryWarmKeepWake("astra", now); !ok {
			t.Fatalf("wake %d should be allowed", i+1)
		}
	}

	h2, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("reload hub: %v", err)
	}
	v := h2.WarmKeepingView(now)
	if !v.Enabled {
		t.Errorf("warm-keeping enabled flag did not persist")
	}
	if v.TotalWakesToday != 5 {
		t.Errorf("persisted wakes today = %d want 5", v.TotalWakesToday)
	}
}

func createV26DraftAndCalendar(t *testing.T, srv *httptest.Server, client *http.Client, cookie *http.Cookie) {
	t.Helper()
	hdr := v26Headers(cookie)
	resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "",
		captainSendReq{Body: "/tugas draf cadangan v2.6"}, hdr)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create draft: %d %s", resp.StatusCode, raw)
	}
	resp, raw = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/calendar/events", "",
		calendarEventReq{Title: "Rapat V2.6", StartAt: "2026-12-20T09:00"}, hdr)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create calendar: %d %s", resp.StatusCode, raw)
	}
}

func TestV26_BackupExportHashAndRestore(t *testing.T) {
	h, srv, cookie := setupV26TestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	createV26DraftAndCalendar(t, srv, client, cookie)

	// Export requires a passkey session.
	resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/backup/export", "", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("export without session: got %d want 401", resp.StatusCode)
	}
	totpCookie, _ := loginWebSession(t, client, srv.URL, true)
	resp, _ = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/backup/export", "", nil, v26Headers(totpCookie))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("export with TOTP: got %d want 403", resp.StatusCode)
	}

	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/backup/export", "", nil,
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("export: %d %s", resp.StatusCode, raw)
	}
	var exported struct {
		OK   bool          `json:"ok"`
		Data backupPackage `json:"data"`
	}
	if err := json.Unmarshal(raw, &exported); err != nil {
		t.Fatalf("unmarshal export: %v (%s)", err, raw)
	}
	if !exported.OK || exported.Data.Payload == nil {
		t.Fatalf("empty export: %s", raw)
	}
	if len(exported.Data.SHA256) != 64 {
		t.Fatalf("export sha256 = %q", exported.Data.SHA256)
	}
	if exported.Data.Counts["task_drafts"] != 1 || exported.Data.Counts["calendar_events"] != 1 {
		t.Errorf("export counts = %+v", exported.Data.Counts)
	}
	// The payload must not serialize tokens/passkeys/sessions.
	payloadRaw, _ := json.Marshal(exported.Data.Payload)
	for _, forbidden := range []string{`"tokens"`, `"passkeys"`, `"web_sessions"`, `"wait_sessions"`, `"web_bootstraps"`} {
		if bytes.Contains(payloadRaw, []byte(forbidden)) {
			t.Errorf("backup payload leaked %s", forbidden)
		}
	}
	// Hash must match the canonical payload.
	canonical, _ := json.Marshal(exported.Data.Payload)
	sum := sha256.Sum256(canonical)
	if hex.EncodeToString(sum[:]) != exported.Data.SHA256 {
		t.Errorf("export hash does not match payload")
	}

	// Wrong hash rejected and state untouched.
	resp, raw = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/backup/restore", "",
		backupRestoreReq{Confirm: true, SHA256: strings.Repeat("0", 64), Backup: exported.Data.Payload}, v26Headers(cookie))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(raw), "WEB_BACKUP_HASH_MISMATCH") {
		t.Fatalf("wrong hash: got %d %s", resp.StatusCode, raw)
	}
	h.mu.Lock()
	draftCount := len(h.taskDrafts)
	calCount := len(h.calendarEvents)
	h.mu.Unlock()
	if draftCount != 1 || calCount != 1 {
		t.Fatalf("wrong hash modified state: drafts=%d calendar=%d", draftCount, calCount)
	}

	// Confirmation is mandatory.
	resp, raw = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/backup/restore", "",
		backupRestoreReq{Confirm: false, SHA256: exported.Data.SHA256, Backup: exported.Data.Payload}, v26Headers(cookie))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(raw), "WEB_BACKUP_CONFIRM_REQUIRED") {
		t.Fatalf("missing confirm: got %d %s", resp.StatusCode, raw)
	}

	// Tampered payload with the original hash is rejected.
	tampered := *exported.Data.Payload
	tampered.TaskDrafts = map[string]*TaskDraft{}
	resp, raw = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/backup/restore", "",
		backupRestoreReq{Confirm: true, SHA256: exported.Data.SHA256, Backup: &tampered}, v26Headers(cookie))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(raw), "WEB_BACKUP_HASH_MISMATCH") {
		t.Fatalf("tampered payload: got %d %s", resp.StatusCode, raw)
	}

	// TOTP cannot restore.
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/backup/restore", "",
		backupRestoreReq{Confirm: true, SHA256: exported.Data.SHA256, Backup: exported.Data.Payload}, v26Headers(totpCookie))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("restore with TOTP: got %d want 403", resp.StatusCode)
	}

	// Clear drafts/calendar, then restore from the JSON upload.
	h.mu.Lock()
	h.taskDrafts = map[string]*TaskDraft{}
	h.calendarEvents = map[string]*CalendarEvent{}
	h.calendarOrder = nil
	h.mu.Unlock()

	resp, raw = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/backup/restore", "",
		backupRestoreReq{Confirm: true, SHA256: exported.Data.SHA256, Backup: exported.Data.Payload}, v26Headers(cookie))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("restore: %d %s", resp.StatusCode, raw)
	}
	assertV26DraftAndCalendarRestored(t, srv, client, cookie)

	// Clear again and restore from a multipart file upload.
	h.mu.Lock()
	h.taskDrafts = map[string]*TaskDraft{}
	h.calendarEvents = map[string]*CalendarEvent{}
	h.calendarOrder = nil
	h.mu.Unlock()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("sha256", exported.Data.SHA256)
	_ = mw.WriteField("confirm", "true")
	fw, err := mw.CreateFormFile("backup", "agentops-v26-backup.json")
	if err != nil {
		t.Fatal(err)
	}
	pkgJSON, _ := json.Marshal(exported.Data)
	if _, err := fw.Write(pkgJSON); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/web/backup/restore", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Cookie", cookie.Name+"="+cookie.Value)
	req.Header.Set("X-AgentOps-CSRF", "1")
	resp2, err := client.Do(req)
	if err != nil {
		t.Fatalf("multipart restore: %v", err)
	}
	rawRestore, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("multipart restore: %d %s", resp2.StatusCode, rawRestore)
	}
	assertV26DraftAndCalendarRestored(t, srv, client, cookie)
}

func assertV26DraftAndCalendarRestored(t *testing.T, srv *httptest.Server, client *http.Client, cookie *http.Cookie) {
	t.Helper()
	hdr := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/board", "", nil, hdr)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("board after restore: %d %s", resp.StatusCode, raw)
	}
	var board struct {
		OK   bool      `json:"ok"`
		Data BoardData `json:"data"`
	}
	if err := json.Unmarshal(raw, &board); err != nil {
		t.Fatal(err)
	}
	if len(board.Data.Drafts) != 1 {
		t.Errorf("restored drafts = %d want 1", len(board.Data.Drafts))
	}
	resp, raw = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/calendar/events", "", nil, hdr)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("calendar after restore: %d %s", resp.StatusCode, raw)
	}
	var cal struct {
		OK   bool `json:"ok"`
		Data struct {
			Count  int                 `json:"count"`
			Events []CalendarEventView `json:"events"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &cal); err != nil {
		t.Fatal(err)
	}
	if cal.Data.Count != 1 || len(cal.Data.Events) != 1 {
		t.Errorf("restored calendar = %+v", cal.Data)
	}
}

func TestV26_AuditExportHashChain(t *testing.T) {
	h, srv, cookie := setupV26TestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/audit/export", "", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("audit export without session: got %d want 401", resp.StatusCode)
	}

	// Create one more audit event through a real readiness action.
	_, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/rollout/status", "",
		rolloutStatusReq{AgentID: "lyra", Status: "bayangan", Reason: "audit uji"}, v26Headers(cookie))

	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/audit/export", "", nil,
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("audit export: %d %s", resp.StatusCode, raw)
	}
	var out struct {
		OK   bool        `json:"ok"`
		Data AuditExport `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal audit export: %v", err)
	}
	if !out.Data.ChainVerified {
		t.Fatalf("audit chain not verified: %q", out.Data.ChainError)
	}
	if out.Data.Count == 0 || len(out.Data.Events) != out.Data.Count {
		t.Fatalf("audit count mismatch: %+v", out.Data)
	}
	if err := VerifyAuditChain(out.Data.Events); err != nil {
		t.Fatalf("exported chain failed verification: %v", err)
	}
	if out.Data.HeadHash != out.Data.Events[len(out.Data.Events)-1].Hash {
		t.Errorf("head hash mismatch")
	}
	evBytes, _ := json.Marshal(out.Data.Events)
	sum := sha256.Sum256(evBytes)
	if out.Data.ExportSHA256 != hex.EncodeToString(sum[:]) {
		t.Errorf("export sha256 mismatch")
	}

	// Tampering is detected, not silently exported as valid.
	h.mu.Lock()
	if len(h.audits) == 0 {
		h.mu.Unlock()
		t.Fatal("no audit events to tamper")
	}
	h.audits[0].Detail += " TAMPERED"
	h.mu.Unlock()

	resp, raw = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/audit/export", "", nil,
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("audit export after tamper: %d %s", resp.StatusCode, raw)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Data.ChainVerified {
		t.Errorf("tampered audit chain still reported as verified")
	}
	if out.Data.ChainError == "" {
		t.Errorf("tampered audit chain produced no chain_error")
	}
}

func TestV26_HardeningHeadersAndBodyLimit(t *testing.T) {
	_, srv, cookie := setupV26TestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}

	resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/", "", nil, nil)
	wantHeaders := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
	}
	for name, want := range wantHeaders {
		if got := resp.Header.Get(name); got != want {
			t.Errorf("%s = %q want %q", name, got, want)
		}
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("UI CSP missing frame-ancestors: %q", csp)
	}

	// Oversized write bodies are rejected before reaching a handler.
	big := strings.NewReader(strings.Repeat("a", 5<<20))
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/web/captain/send", big)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", cookie.Name+"="+cookie.Value)
	req.Header.Set("X-AgentOps-CSRF", "1")
	respBig, err := client.Do(req)
	if err != nil {
		t.Fatalf("oversized request: %v", err)
	}
	defer respBig.Body.Close()
	if respBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: got %d want 413", respBig.StatusCode)
	}
}

func TestV26_LoginRateLimit(t *testing.T) {
	cfg := TestConfig(t.TempDir())
	cfg.LoginRateLimitPerMin = 3
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	var lastStatus int
	var lastRetry string
	for i := 0; i < 5; i++ {
		resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/totp", "",
			totpReq{Code: "000000"}, nil)
		lastStatus = resp.StatusCode
		lastRetry = resp.Header.Get("Retry-After")
	}
	if lastStatus != http.StatusTooManyRequests {
		t.Fatalf("login rate limit: last status %d want 429", lastStatus)
	}
	if lastRetry != "60" {
		t.Errorf("Retry-After = %q want 60", lastRetry)
	}
}

func TestV26_BootstrapNotHardcodedAndTestAuthOff(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.DataDir = dir
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// The old compiled-in bootstrap code must not work.
	resp, _ := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/bootstrap", "",
		map[string]string{"bootstrap_code": "bootstrap-v2-secret"}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("hardcoded bootstrap accepted: got %d want 401", resp.StatusCode)
	}

	// A random code is generated and written with 0600 for the operator.
	path := dir + "/bootstrap_code.txt"
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("generated bootstrap file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("bootstrap file mode = %o want 600", info.Mode().Perm())
	}
	rawCode, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	code := strings.TrimSpace(string(rawCode))
	if len(code) < 32 {
		t.Fatalf("generated bootstrap code too short: %q", code)
	}
	resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/bootstrap", "",
		map[string]string{"bootstrap_code": code}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("generated bootstrap rejected: %d %s", resp.StatusCode, raw)
	}

	// The virtual passkey signature is a test-only shortcut; production
	// DefaultConfig must reject it.
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/finish", "",
		passkeyFinishReq{CredentialID: "cred1", Signature: "sig1"}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("virtual passkey signature accepted outside tests: got %d want 401", resp.StatusCode)
	}

	// The old hardcoded TOTP code must not work without an explicit secret.
	resp, _ = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/totp", "",
		totpReq{Code: "123456"}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("hardcoded TOTP accepted outside tests: got %d want 401", resp.StatusCode)
	}
}
