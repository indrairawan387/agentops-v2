package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"
)

// V2.6 audit export: the session endpoint returns the append-only audit log
// with its SHA-256 hash chain verified server-side. A broken or tampered chain
// is reported instead of being silently exported as valid.

type AuditExport struct {
	SchemaVersion int          `json:"schema_version"`
	ExportedAt    time.Time    `json:"exported_at"`
	Count         int          `json:"count"`
	ChainVerified bool         `json:"chain_verified"`
	ChainError    string       `json:"chain_error,omitempty"`
	HeadHash      string       `json:"head_hash,omitempty"`
	ExportSHA256  string       `json:"export_sha256"`
	Events        []AuditEvent `json:"events"`
}

func (h *Hub) handleWebAuditExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	// R.A.V.E.N. kecil-1: audit export requires a passkey session,
	// same as backup export; a limited TOTP session is not enough.
	if _, ok := h.requirePasskeySession(w, r); !ok {
		return
	}

	h.mu.Lock()
	events := make([]AuditEvent, len(h.audits))
	copy(events, h.audits)
	h.mu.Unlock()

	out := AuditExport{
		SchemaVersion: 1,
		ExportedAt:    time.Now().UTC(),
		Count:         len(events),
		Events:        events,
	}
	if len(events) > 0 {
		out.HeadHash = events[len(events)-1].Hash
	}
	if err := VerifyAuditChain(events); err != nil {
		out.ChainVerified = false
		out.ChainError = err.Error()
	} else {
		out.ChainVerified = true
	}
	// Export digest over the exact event list, independent of the chain
	// check, so a consumer can compare two exports byte-for-byte.
	if b, err := json.Marshal(events); err == nil {
		sum := sha256.Sum256(b)
		out.ExportSHA256 = hex.EncodeToString(sum[:])
	}

	h.writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "data": out})
}
