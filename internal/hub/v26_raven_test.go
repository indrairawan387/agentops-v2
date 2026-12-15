package hub

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// R.A.V.E.N. S1/S2/kecil-1 regression tests (Tugas 65).
func TestV26_RestoreKeepsDecidedApprovalAndWarmBrake(t *testing.T) {
	h, srv, cookie := setupV26TestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	now := time.Now().UTC()
	day := now.Format("2006-01-02")

	h.mu.Lock()
	h.approvals["ap1"] = &Approval{ID: "ap1", Title: "uji", Status: ApprovalApproved, DecidedAt: now, DecidedBy: "indra", Decision: "approved"}
	h.approvalOrder = []string{"ap1"}
	if h.keepaliveUsage == nil {
		h.keepaliveUsage = map[string]map[string]int{}
	}
	h.keepaliveUsage["grey"] = map[string]int{day: 40}
	h.mu.Unlock()

	// Old backup: same approval still pending, warm counter at 0.
	payload := &backupPayload{
		Approvals:      map[string]*Approval{"ap1": {ID: "ap1", Title: "uji", Status: ApprovalPending}},
		ApprovalOrder:  []string{"ap1"},
		KeepaliveUsage: map[string]map[string]int{"grey": {day: 0}},
	}
	hash, err := computeBackupHash(payload)
	if err != nil {
		t.Fatal(err)
	}
	resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/backup/restore", "",
		backupRestoreReq{Confirm: true, SHA256: hash, Backup: payload}, v26Headers(cookie))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("restore: %d %s", resp.StatusCode, raw)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if got := h.approvals["ap1"].Status; got != ApprovalApproved {
		t.Errorf("S1: decided approval overwritten by restore, status=%s", got)
	}
	if got := h.keepaliveUsage["grey"][day]; got != 40 {
		t.Errorf("S2: warm brake lowered by restore, count=%d want 40", got)
	}
}

func TestV26_AuditExportRequiresPasskey(t *testing.T) {
	_, srv, cookie := setupV26TestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	totpCookie, _ := loginWebSession(t, client, srv.URL, true)
	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/audit/export", "", nil, v26Headers(totpCookie))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("audit export with TOTP: got %d want 403 (%s)", resp.StatusCode, raw)
	}
	resp, raw = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/web/audit/export", "", nil,
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("audit export with passkey: %d %s", resp.StatusCode, raw)
	}
	var out struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || !out.OK {
		t.Fatalf("audit export body: %s", raw)
	}
}
