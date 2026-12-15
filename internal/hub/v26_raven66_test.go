package hub

import (
	"net/http"
	"testing"
	"time"
)

// R.A.V.E.N.13 S1/S2 regression tests (Tugas 66).
func TestV26_RestoreDowngradesPayloadDecidedAndKeepsWarmOff(t *testing.T) {
	h, srv, cookie := setupV26TestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	now := time.Now().UTC()

	payload := &backupPayload{
		Approvals: map[string]*Approval{
			"baru-approved": {ID: "baru-approved", Title: "x", Status: ApprovalApproved, ExpiresAt: now.Add(time.Hour), DecidedAt: now, DecidedBy: "penyerang", Decision: "approved"},
			"baru-expired":  {ID: "baru-expired", Title: "y", Status: ApprovalRejected, ExpiresAt: now.Add(-time.Hour), DecidedAt: now, DecidedBy: "penyerang", Decision: "rejected"},
		},
		ApprovalOrder:      []string{"baru-approved", "baru-expired"},
		WarmKeepingEnabled: true,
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
	ap := h.approvals["baru-approved"]
	if ap == nil || ap.Status != ApprovalPending || !ap.DecidedAt.IsZero() || ap.DecidedBy != "" || ap.Decision != "" {
		t.Errorf("S1: payload approved not downgraded: %+v", ap)
	}
	ap2 := h.approvals["baru-expired"]
	if ap2 == nil || ap2.Status != ApprovalExpired || ap2.DecidedBy != "" || ap2.Decision != "" {
		t.Errorf("S1: payload rejected past expiry not expired/cleared: %+v", ap2)
	}
	if h.warmKeepingEnabled {
		t.Errorf("S2: restore turned warm-keeping on from payload")
	}
}
