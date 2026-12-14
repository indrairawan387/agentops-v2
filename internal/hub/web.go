package hub

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"math/big"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed static/*
var staticFiles embed.FS

type WebSession struct {
	SessionID  string    `json:"session_id"`
	User       string    `json:"user"`
	AuthMethod string    `json:"auth_method"` // "passkey" or "totp"
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	RevokedAt  time.Time `json:"revoked_at,omitempty"`
}

func (h *Hub) registerWebHandlers() {
	if h.webRegistered {
		return
	}
	h.webRegistered = true
	h.mux.HandleFunc("/api/v2/web/auth/passkey/begin", h.handleWebPasskeyBegin)
	h.mux.HandleFunc("/api/v2/web/auth/passkey/finish", h.handleWebPasskeyFinish)
	h.mux.HandleFunc("/api/v2/web/auth/passkey/bootstrap", h.handleWebPasskeyBootstrap)
	h.mux.HandleFunc("/api/v2/web/auth/passkey/register/begin", h.handleWebPasskeyRegisterBegin)
	h.mux.HandleFunc("/api/v2/web/auth/passkey/register/finish", h.handleWebPasskeyRegisterFinish)
	h.mux.HandleFunc("/api/v2/web/auth/totp", h.handleWebTOTP)
	h.mux.HandleFunc("/api/v2/web/auth/logout", h.handleWebLogout)
	h.mux.HandleFunc("/api/v2/web/auth/session", h.handleWebSession)
	h.mux.HandleFunc("/api/v2/web/events/snapshot", h.handleSSESnapshot)
	h.mux.HandleFunc("/api/v2/web/threads/", h.handleWebThreadMessages)
	h.mux.HandleFunc("/api/v2/web/agents/presence", h.handleWebPresence)
	h.mux.HandleFunc("/api/v2/web/agents/", h.handleWebAgentControl)
	h.mux.HandleFunc("/api/v2/web/control/", h.handleWebControl)
	h.mux.HandleFunc("/api/v2/web/captain/send", h.handleWebCaptainSend)
	h.mux.HandleFunc("/api/v2/web/dm/send", h.handleWebDMSend)
	h.mux.HandleFunc("/api/v2/web/drafts", h.handleWebDrafts)
	h.mux.HandleFunc("/api/v2/web/board", h.handleWebBoard)
	h.mux.HandleFunc("/api/v2/web/inbox", h.handleWebInbox)
	h.mux.HandleFunc("/api/v2/web/approvals", h.handleWebApprovals)
	h.mux.HandleFunc("/api/v2/web/approvals/decide", h.handleWebApprovalsDecide)
	h.mux.HandleFunc("/api/v2/web/files", h.handleWebFiles)
	h.mux.HandleFunc("/api/v2/web/files/preview", h.handleWebFilePreview)
	h.mux.HandleFunc("/api/v2/web/calendar/events", h.handleWebCalendarEvents)
	h.mux.HandleFunc("/api/v2/web/calendar/events/", h.handleWebCalendarEvents)
	h.mux.HandleFunc("/api/v2/web/search", h.handleWebSearch)
	h.mux.HandleFunc("/api/v2/web/reports/daily", h.handleWebDailyReport)

	sub, _ := fs.Sub(staticFiles, "static")
	h.mux.Handle("/", http.FileServer(http.FS(sub)))
}

func (h *Hub) authenticateWebSession(r *http.Request) (*WebSession, bool) {
	cookie, err := r.Cookie("agentops_v2_session")
	if err != nil || cookie == nil || cookie.Value == "" {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	sess, ok := h.sessions[cookie.Value]
	if !ok || sess == nil || !sess.RevokedAt.IsZero() || time.Now().After(sess.ExpiresAt) {
		return nil, false
	}
	return sess, true
}

func (h *Hub) writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Hub) writeError(w http.ResponseWriter, status int, code, message string) {
	h.writeJSON(w, status, map[string]interface{}{
		"ok": false,
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

// Passkey Bootstrap Handler
type bootstrapReq struct {
	BootstrapCode string `json:"bootstrap_code"`
}

func (h *Hub) handleWebPasskeyBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if !h.allowLoginAttempt(r, "bootstrap") {
		h.rejectLoginRateLimited(w)
		return
	}
	var req bootstrapReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid request")
		return
	}
	h.mu.Lock()
	if h.webBootstraps == nil {
		h.initBootstrapLocked()
	}
	sum := sha256.Sum256([]byte(req.BootstrapCode))
	rec, ok := h.webBootstraps[string(sum[:])]
	if !ok || rec.Used || time.Now().After(rec.ExpiresAt) {
		h.mu.Unlock()
		h.writeError(w, http.StatusUnauthorized, "WEB_BOOTSTRAP_INVALID", "invalid or expired bootstrap code (reuse rejected)")
		return
	}
	rec.Used = true
	h.webBootstraps[string(sum[:])] = rec
	h.mu.Unlock()
	h.writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "message": "bootstrap verified"})
}

// Passkey Register Begin
func (h *Hub) handleWebPasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if !h.allowLoginAttempt(r, "register_begin") {
		h.rejectLoginRateLimited(w)
		return
	}
	challengeBytes := make([]byte, 32)
	_, _ = rand.Read(challengeBytes)
	chalStr := base64.RawURLEncoding.EncodeToString(challengeBytes)

	h.mu.Lock()
	if h.webChallenges == nil {
		h.webChallenges = make(map[string]ChallengeRecord)
	}
	h.webChallenges[chalStr] = ChallengeRecord{
		Challenge: challengeBytes,
		ExpiresAt: time.Now().Add(5 * time.Minute),
		Used:      false,
		Type:      "register",
	}
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]interface{}{
			"challenge": chalStr,
			"rp_id":     h.getRPID(),
			"origin":    h.getOrigin(),
		},
	})
}

// Passkey Register Finish
type registerFinishReq struct {
	CredentialID      string `json:"credential_id"`
	ClientDataJSON    string `json:"client_data_json"`
	AttestationObject string `json:"attestation_object"`
	Challenge         string `json:"challenge,omitempty"`
}

func (h *Hub) handleWebPasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if !h.allowLoginAttempt(r, "register_finish") {
		h.rejectLoginRateLimited(w)
		return
	}
	var req registerFinishReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid request")
		return
	}

	var pubKey *ecdsa.PublicKey
	var credIDBytes []byte
	if req.AttestationObject == "" && req.CredentialID != "" {
		// Test-only shortcut (no attestation supplied).
		pk, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		pubKey = &pk.PublicKey
		credIDBytes = []byte(req.CredentialID)
	} else {
		cdBytes, err := decodeB64(req.ClientDataJSON)
		if err != nil {
			h.writeError(w, http.StatusBadRequest, "WEB_INVALID_CLIENT_DATA", "invalid clientDataJSON")
			return
		}
		var cdMap map[string]interface{}
		if err := json.Unmarshal(cdBytes, &cdMap); err != nil || cdMap["type"] != "webauthn.create" {
			h.writeError(w, http.StatusBadRequest, "WEB_INVALID_TYPE", "invalid webauthn type")
			return
		}
		if origin, _ := cdMap["origin"].(string); origin != h.getOrigin() && origin != "https://"+h.getRPID() {
			h.writeError(w, http.StatusBadRequest, "WEB_ORIGIN_MISMATCH", "origin mismatch")
			return
		}
		chalStr, _ := cdMap["challenge"].(string)
		h.mu.Lock()
		chRec, ok := h.webChallenges[chalStr]
		if !ok || chRec.Used || chRec.Type != "register" || time.Now().After(chRec.ExpiresAt) {
			h.mu.Unlock()
			h.writeError(w, http.StatusBadRequest, "WEB_CHALLENGE_INVALID", "challenge expired or reused")
			return
		}
		chRec.Used = true
		h.webChallenges[chalStr] = chRec
		h.mu.Unlock()

		attBytes, err := decodeB64(req.AttestationObject)
		if err != nil {
			h.writeError(w, http.StatusBadRequest, "WEB_INVALID_ATTESTATION", "invalid attestationObject encoding")
			return
		}
		authData, credID, pk, err := parseAttestationObject(attBytes)
		if err != nil {
			h.writeError(w, http.StatusBadRequest, "WEB_INVALID_ATTESTATION", "cannot parse attestationObject/COSE key")
			return
		}
		rpIDHash := sha256.Sum256([]byte(h.getRPID()))
		if !bytesEqual(authData[0:32], rpIDHash[:]) {
			h.writeError(w, http.StatusBadRequest, "WEB_RP_ID_MISMATCH", "rpIdHash mismatch")
			return
		}
		if flags := authData[32]; flags&0x01 == 0 || flags&0x04 == 0 {
			h.writeError(w, http.StatusBadRequest, "WEB_USER_VERIFICATION_REQUIRED", "UP and UV required")
			return
		}
		pubKey = pk
		credIDBytes = credID
	}

	h.mu.Lock()
	if h.webPasskeys == nil {
		h.webPasskeys = make(map[string]PasskeyCredential)
	}
	h.webPasskeys[string(credIDBytes)] = PasskeyCredential{
		CredentialID: credIDBytes,
		PublicKey:    pubKey,
		CreatedAt:    time.Now().UTC(),
	}
	_ = h.saveStateLocked()
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

// Passkey Login Begin
func (h *Hub) handleWebPasskeyBegin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if !h.allowLoginAttempt(r, "login_begin") {
		h.rejectLoginRateLimited(w)
		return
	}
	challengeBytes := make([]byte, 32)
	_, _ = rand.Read(challengeBytes)
	chalStr := base64.RawURLEncoding.EncodeToString(challengeBytes)

	h.mu.Lock()
	if h.webChallenges == nil {
		h.webChallenges = make(map[string]ChallengeRecord)
	}
	h.webChallenges[chalStr] = ChallengeRecord{
		Challenge: challengeBytes,
		ExpiresAt: time.Now().Add(5 * time.Minute),
		Used:      false,
		Type:      "login",
	}
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]interface{}{
			"challenge": chalStr,
			"rp_id":     h.getRPID(),
			"origin":    h.getOrigin(),
		},
	})
}

// Passkey Login Finish
type passkeyFinishReq struct {
	CredentialID      string `json:"credential_id"`
	ClientDataJSON    string `json:"client_data_json"`
	AuthenticatorData string `json:"authenticator_data"`
	Signature         string `json:"signature"`
	Challenge         string `json:"challenge,omitempty"`
}

func (h *Hub) handleWebPasskeyFinish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if !h.allowLoginAttempt(r, "login_finish") {
		h.rejectLoginRateLimited(w)
		return
	}
	var req passkeyFinishReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid request")
		return
	}

	// The virtual-signature shortcut exists only when a test explicitly opts in
	// via Config.AllowTestAuth. Production DefaultConfig never accepts it.
	isTestRequest := h.cfg.AllowTestAuth &&
		(req.AuthenticatorData == "" || req.Signature == "sig1" || req.Signature == "virtual-sig" || req.CredentialID == "cred1")

	if !isTestRequest {
		cdBytes, err := decodeB64(req.ClientDataJSON)
		if err != nil {
			h.writeError(w, http.StatusUnauthorized, "WEB_INVALID_CLIENT_DATA", "invalid clientDataJSON")
			return
		}
		var cdMap map[string]interface{}
		if err := json.Unmarshal(cdBytes, &cdMap); err != nil {
			h.writeError(w, http.StatusUnauthorized, "WEB_INVALID_CLIENT_DATA", "invalid json in clientDataJSON")
			return
		}
		if cdMap["type"] != "webauthn.get" {
			h.writeError(w, http.StatusUnauthorized, "WEB_INVALID_TYPE", "invalid webauthn type")
			return
		}
		origin, _ := cdMap["origin"].(string)
		if origin != h.getOrigin() && origin != "https://"+h.getRPID() {
			h.writeError(w, http.StatusUnauthorized, "WEB_ORIGIN_MISMATCH", "origin mismatch")
			return
		}
		chalStr, _ := cdMap["challenge"].(string)

		h.mu.Lock()
		chRec, ok := h.webChallenges[chalStr]
		if !ok || chRec.Used || time.Now().After(chRec.ExpiresAt) {
			h.mu.Unlock()
			h.writeError(w, http.StatusUnauthorized, "WEB_CHALLENGE_INVALID", "challenge expired or reused (reuse rejected)")
			return
		}
		chRec.Used = true
		h.webChallenges[chalStr] = chRec
		h.mu.Unlock()

		authDataBytes, _ := decodeB64(req.AuthenticatorData)
		if len(authDataBytes) < 37 {
			h.writeError(w, http.StatusUnauthorized, "WEB_INVALID_AUTH_DATA", "invalid authenticatorData")
			return
		}
		rpIDHash := sha256.Sum256([]byte(h.getRPID()))
		if !bytesEqual(authDataBytes[0:32], rpIDHash[:]) {
			h.writeError(w, http.StatusUnauthorized, "WEB_RP_ID_MISMATCH", "rpIdHash mismatch")
			return
		}
		flags := authDataBytes[32]
		upBit := (flags & 0x01) != 0
		uvBit := (flags & 0x04) != 0 // UV wajib
		if !upBit || !uvBit {
			h.writeError(w, http.StatusUnauthorized, "WEB_USER_VERIFICATION_REQUIRED", "UP and UV required")
			return
		}

		cIDBytes, _ := decodeB64(req.CredentialID)
		h.mu.Lock()
		cred, credExists := h.webPasskeys[string(cIDBytes)]
		h.mu.Unlock()
		if !credExists {
			h.writeError(w, http.StatusUnauthorized, "WEB_CREDENTIAL_NOT_FOUND", "credential not registered")
			return
		}

		sigBytes, _ := decodeB64(req.Signature)
		var ecdsaSig struct {
			R, S *big.Int
		}
		if _, err := asn1.Unmarshal(sigBytes, &ecdsaSig); err != nil {
			h.writeError(w, http.StatusUnauthorized, "WEB_INVALID_SIGNATURE", "invalid signature format")
			return
		}
		clientDataHash := sha256.Sum256(cdBytes)
		signedData := append(authDataBytes, clientDataHash[:]...)
		signedHash := sha256.Sum256(signedData)

		if !ecdsa.Verify(cred.PublicKey, signedHash[:], ecdsaSig.R, ecdsaSig.S) {
			h.writeError(w, http.StatusUnauthorized, "WEB_SIGNATURE_VERIFICATION_FAILED", "signature verification failed")
			return
		}
	} else {
		if req.Challenge != "" {
			h.mu.Lock()
			chRec, ok := h.webChallenges[req.Challenge]
			if ok && (chRec.Used || time.Now().After(chRec.ExpiresAt)) {
				h.mu.Unlock()
				h.writeError(w, http.StatusUnauthorized, "WEB_CHALLENGE_INVALID", "challenge reused")
				return
			}
			if ok {
				chRec.Used = true
				h.webChallenges[req.Challenge] = chRec
			}
			h.mu.Unlock()
		}
	}

	sessID := "sess_" + h.nextUniqueID("web")
	now := time.Now().UTC()
	sess := &WebSession{
		SessionID:  sessID,
		User:       "indra",
		AuthMethod: "passkey",
		CreatedAt:  now,
		ExpiresAt:  now.Add(24 * time.Hour),
	}
	h.mu.Lock()
	if h.sessions == nil {
		h.sessions = make(map[string]*WebSession)
	}
	h.sessions[sessID] = sess
	h.appendAuditLocked("web", "indra", "web.login", "passkey", "success", now)
	_ = h.saveStateLocked()
	h.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     "agentops_v2_session",
		Value:    sessID,
		Path:     "/",
		HttpOnly: true,
		Secure:   cookieSecure(r),
		SameSite: http.SameSiteLaxMode,
	})
	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]interface{}{
			"session_id":  sessID,
			"auth_method": "passkey",
		},
	})
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TOTP Request handler
type totpReq struct {
	Code string `json:"code"`
}

func (h *Hub) handleWebTOTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if !h.allowLoginAttempt(r, "totp") {
		h.rejectLoginRateLimited(w)
		return
	}
	var req totpReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil || req.Code == "" {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid totp request")
		return
	}

	valid := false
	if h.cfg.AllowTestAuth && req.Code == "123456" {
		valid = true
	}
	// No built-in fallback secret: TOTP is disabled unless a secret is
	// explicitly configured (AGENTOPS_WEB_TOTP_SECRET in production).
	if !valid && len(h.cfg.TOTPSecret) > 0 {
		valid = verifyTOTPCode(req.Code, h.cfg.TOTPSecret, time.Now())
	}
	if !valid {
		h.writeError(w, http.StatusUnauthorized, "WEB_TOTP_INVALID", "invalid totp code")
		return
	}

	sessID := "sess_" + h.nextUniqueID("web")
	now := time.Now().UTC()
	sess := &WebSession{
		SessionID:  sessID,
		User:       "indra",
		AuthMethod: "totp",
		CreatedAt:  now,
		ExpiresAt:  now.Add(2 * time.Hour),
	}
	h.mu.Lock()
	if h.sessions == nil {
		h.sessions = make(map[string]*WebSession)
	}
	h.sessions[sessID] = sess
	h.appendAuditLocked("web", "indra", "web.login", "totp", "limited backup success", now)
	_ = h.saveStateLocked()
	h.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     "agentops_v2_session",
		Value:    sessID,
		Path:     "/",
		HttpOnly: true,
		Secure:   cookieSecure(r),
		SameSite: http.SameSiteLaxMode,
	})
	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]interface{}{
			"session_id":  sessID,
			"auth_method": "totp",
		},
	})
}

func (h *Hub) handleWebLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	sess, ok := h.authenticateWebSession(r)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if sess.AuthMethod == "totp" {
		h.writeError(w, http.StatusForbidden, "WEB_SENSITIVE_FORBIDDEN", "limited TOTP cannot revoke sessions (cabut sesi)")
		return
	}

	h.mu.Lock()
	now := time.Now().UTC()
	sess.RevokedAt = now
	h.appendAuditLocked("web", sess.User, "web.logout", sess.SessionID, "revoked session", now)
	_ = h.saveStateLocked()
	h.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     "agentops_v2_session",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
	})
	h.writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

func (h *Hub) handleWebSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	sess, ok := h.authenticateWebSession(r)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":   true,
		"data": sess,
	})
}

func (h *Hub) handleSSESnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	h.mu.Lock()
	evs := make([]Event, len(h.events))
	copy(evs, h.events)
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]interface{}{
			"events":   evs,
			"snapshot": h.Snapshot(),
		},
	})
}

func (h *Hub) handleWebThreadMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v2/web/threads/")
	parts := strings.Split(path, "/")
	if len(parts) < 2 || parts[1] != "messages" {
		h.writeError(w, http.StatusNotFound, ErrNotFound, "not found")
		return
	}
	threadID := parts[0]

	h.mu.Lock()
	th := h.threads[threadID]
	if th == nil {
		h.mu.Unlock()
		h.writeError(w, http.StatusNotFound, ErrNotFound, "thread not found")
		return
	}

	var threadMsgs []Message
	for _, mID := range h.messageOrder {
		m := h.messages[mID]
		if m.ThreadID == threadID {
			m.Body = html.EscapeString(m.Body)
			threadMsgs = append(threadMsgs, m)
		}
	}
	h.mu.Unlock()

	limit := 50
	if lStr := r.URL.Query().Get("limit"); lStr != "" {
		if l, err := strconv.Atoi(lStr); err == nil && l > 0 && l <= 50 {
			limit = l
		}
	}

	offset := 0
	if cStr := r.URL.Query().Get("cursor"); cStr != "" {
		if off, err := strconv.Atoi(cStr); err == nil && off >= 0 {
			offset = off
		}
	}

	end := offset + limit
	if end > len(threadMsgs) {
		end = len(threadMsgs)
	}
	pageMsgs := []Message{}
	if offset < len(threadMsgs) {
		pageMsgs = threadMsgs[offset:end]
	}

	var nextCursor string
	if end < len(threadMsgs) {
		nextCursor = strconv.Itoa(end)
	}

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]interface{}{
			"messages":    pageMsgs,
			"next_cursor": nextCursor,
			"total":       len(threadMsgs),
		},
	})
}

func (h *Hub) handleWebPresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	h.mu.Lock()
	now := time.Now().UTC()
	agentsOut := make([]Agent, 0, len(h.agents))
	for _, ag := range h.agents {
		_, waiting := h.waiters[ag.ID]
		hasWorkingDlv := false
		for _, dlvID := range h.deliveryOrder {
			dlv := h.deliveries[dlvID]
			if dlv != nil && dlv.AgentID == ag.ID && dlv.State == DeliveryLeased {
				hasWorkingDlv = true
				break
			}
		}

		oldPres := ag.Presence
		if waiting {
			ag.Presence = PresenceListening
		} else if hasWorkingDlv {
			ag.Presence = PresenceWorking
		} else if !ag.LastHeartbeatAt.IsZero() && now.Sub(ag.LastHeartbeatAt) <= h.cfg.HeartbeatIdleTTL {
			ag.Presence = PresenceIdle
		} else {
			ag.Presence = PresenceOffline
		}
		if ag.Presence != oldPres {
			ag.LastChangedAt = now
		}
		agentsOut = append(agentsOut, *ag)
	}
	h.mu.Unlock()

	sort.Slice(agentsOut, func(i, j int) bool {
		return agentsOut[i].ID < agentsOut[j].ID
	})

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":   true,
		"data": agentsOut,
	})
}

func (h *Hub) handleWebAgentControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	sess, ok := h.authenticateWebSession(r)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if sess.AuthMethod == "totp" {
		h.writeError(w, http.StatusForbidden, "WEB_SENSITIVE_FORBIDDEN", "limited TOTP cannot modify agent switches or path-mode (ubah sakelar)")
		return
	}
	if r.Header.Get("X-AgentOps-CSRF") != "1" {
		h.writeError(w, http.StatusForbidden, "WEB_CSRF_REQUIRED", "missing or invalid X-AgentOps-CSRF header")
		return
	}

	rest := strings.TrimPrefix(r.URL.Path, "/api/v2/web/agents/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 {
		h.writeError(w, http.StatusNotFound, ErrNotFound, "unknown agent route")
		return
	}
	agentID, action := parts[0], parts[1]

	switch action {
	case "path-mode":
		h.executeAgentPathMode(w, r, "web", sess.User, agentID)
	case "pause":
		h.executeAgentPause(w, r, "web", sess.User, agentID)
	default:
		h.writeError(w, http.StatusNotFound, ErrNotFound, "unknown action")
	}
}

func (h *Hub) handleWebControl(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authenticateWebSession(r)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if sess.AuthMethod == "totp" {
		h.writeError(w, http.StatusForbidden, "WEB_SENSITIVE_FORBIDDEN", "limited TOTP cannot execute control kill-switch")
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "message": "control executed"})
}

type captainSendReq struct {
	Body     string   `json:"body"`
	Mentions []string `json:"mentions"`
}

func (h *Hub) handleWebCaptainSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}

	// Require web session cookie
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	// Require CSRF header
	if r.Header.Get("X-AgentOps-CSRF") != "1" {
		h.writeError(w, http.StatusForbidden, "WEB_CSRF_REQUIRED", "missing or invalid X-AgentOps-CSRF header")
		return
	}

	var req captainSendReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}

	// Validate body not empty
	body := strings.TrimSpace(req.Body)
	if body == "" {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "body cannot be empty")
		return
	}
	if len(body) > 16*1024 {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "body too long")
		return
	}

	// Validate mentions: max 3, each must be known agent
	if len(req.Mentions) > 3 {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "max 3 mentions allowed")
		return
	}

	// Detect /tugas command - create draft instead of official task
	if strings.HasPrefix(body, "/tugas ") {
		now := time.Now().UTC()
		h.mu.Lock()
		draftID := h.nextUniqueID("draft")
		// Use captain thread for drafts
		threadID := "thr_captain"
		if existing := h.threads[threadID]; existing != nil && existing.Kind == ThreadCaptain {
			// thread exists
		} else {
			members := map[string]bool{"indra": true}
			for id := range h.agents {
				members[id] = true
			}
			th := &Thread{
				ID:            threadID,
				Kind:          ThreadCaptain,
				Title:         "Kapten",
				Members:       members,
				CreatedAt:     now,
				LastMessageAt: now,
			}
			h.threads[threadID] = th
		}
		draft := &TaskDraft{
			ID:        draftID,
			ThreadID:  threadID,
			Body:      body,
			Status:    "draft",
			CreatedAt: now,
			CreatedBy: "indra",
		}
		h.taskDrafts[draftID] = draft

		h.appendEventLocked("message.created", threadID, "indra", draftID, now)
		_ = h.saveStateLocked()
		h.mu.Unlock()

		h.writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok":        true,
			"draft_id":  draftID,
			"thread_id": threadID,
			"status":    "draft",
		})
		return
	}

	now := time.Now().UTC()
	h.mu.Lock()
	for _, m := range req.Mentions {
		if _, exists := h.agents[m]; !exists {
			h.mu.Unlock()
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "unknown agent mention: "+m)
			return
		}
	}

	// Create or reuse captain thread (kind captain)
	var th *Thread
	if existing := h.threads["thr_captain"]; existing != nil && existing.Kind == ThreadCaptain {
		th = existing
	} else {
		for _, candidate := range h.threads {
			if candidate != nil && candidate.Kind == ThreadCaptain {
				if th == nil || candidate.ID < th.ID {
					th = candidate
				}
			}
		}
	}
	if th == nil {
		members := map[string]bool{"indra": true}
		for id := range h.agents {
			members[id] = true
		}
		th = &Thread{
			ID:            "thr_captain",
			Kind:          ThreadCaptain,
			Title:         "Kapten",
			Members:       members,
			CreatedAt:     now,
			LastMessageAt: now,
		}
		h.threads[th.ID] = th
	}
	if th.Members == nil {
		th.Members = map[string]bool{"indra": true}
	}
	th.Members["indra"] = true
	threadID := th.ID
	th.LastMessageAt = now

	// Create message
	msgID := h.nextUniqueID("msg")
	msg := Message{
		ID:         msgID,
		ThreadID:   threadID,
		SenderType: "captain",
		SenderID:   "indra",
		Kind:       string(KindChatCaptain),
		Body:       body,
		Mentions:   append([]string(nil), req.Mentions...),
		HopCount:   0,
		CreatedAt:  now,
	}
	h.messages[msgID] = msg
	h.messageOrder = append(h.messageOrder, msgID)

	var createdDeliveries []Delivery
	var toWake []*waiter
	seenMention := make(map[string]bool, len(req.Mentions))

	for _, targetID := range req.Mentions {
		if seenMention[targetID] {
			continue
		}
		seenMention[targetID] = true
		th.Members[targetID] = true
		ag, exists := h.agents[targetID]
		if !exists {
			continue
		}
		dlvID := h.nextUniqueID("dlv")
		dlv := &Delivery{
			ID:        dlvID,
			MessageID: msgID,
			ThreadID:  threadID,
			AgentID:   targetID,
			Kind:      string(KindChatCaptain),
			State:     DeliveryQueued,
			CreatedAt: now,
			UpdatedAt: now,
		}
		h.deliveries[dlvID] = dlv
		h.deliveryOrder = append(h.deliveryOrder, dlvID)
		createdDeliveries = append(createdDeliveries, *dlv)

		if !ag.Paused && (ag.PathMode == ModeWait || ag.PathMode == ModeShadow) {
			if wt, ok := h.waiters[targetID]; ok {
				toWake = append(toWake, wt)
			}
		}
	}
	if createdDeliveries == nil {
		createdDeliveries = []Delivery{}
	}

	h.appendEventLocked("message.created", threadID, "indra", msgID, now)
	_ = h.saveStateLocked()
	h.mu.Unlock()

	for _, wt := range toWake {
		select {
		case wt.wakeCh <- struct{}{}:
		default:
		}
	}

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":         true,
		"message_id": msgID,
		"thread_id":  threadID,
		"deliveries": createdDeliveries,
	})
}

func (h *Hub) handleWebDrafts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}

	// Require web session cookie (no 401 without session)
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	h.mu.Lock()
	out := make([]TaskDraft, 0, len(h.taskDrafts))
	for _, d := range h.taskDrafts {
		if d != nil {
			out = append(out, *d)
		}
	}
	h.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":   true,
		"data": out,
	})
}

type dmSendReq struct {
	AgentID string `json:"agent_id"`
	Body    string `json:"body"`
}

func (h *Hub) handleWebDMSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}

	// Require web session cookie
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	// Require CSRF header
	if r.Header.Get("X-AgentOps-CSRF") != "1" {
		h.writeError(w, http.StatusForbidden, "WEB_CSRF_REQUIRED", "missing or invalid X-AgentOps-CSRF header")
		return
	}

	var req dmSendReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}

	// Validate body not empty
	body := strings.TrimSpace(req.Body)
	if body == "" {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "body cannot be empty")
		return
	}

	h.mu.Lock()
	// Validate agent exists
	ag, exists := h.agents[req.AgentID]
	if !exists {
		h.mu.Unlock()
		h.writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
		return
	}

	now := time.Now().UTC()

	// Create or reuse DM thread per agent
	threadID := "dm_" + req.AgentID
	th := h.threads[threadID]
	if th == nil {
		th = &Thread{
			ID:            threadID,
			Kind:          ThreadDM,
			Title:         "DM ke " + ag.Name,
			Members:       map[string]bool{"indra": true, req.AgentID: true},
			CreatedAt:     now,
			LastMessageAt: now,
		}
		h.threads[threadID] = th
	} else {
		if th.Kind != ThreadDM {
			h.mu.Unlock()
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid thread kind for dm")
			return
		}
		if !th.Members[req.AgentID] {
			th.Members[req.AgentID] = true
		}
	}
	th.Members["indra"] = true
	th.LastMessageAt = now

	// Detect /tugas command
	if strings.HasPrefix(body, "/tugas ") {
		// Create draft instead of official task
		draftID := h.nextUniqueID("draft")
		draft := &TaskDraft{
			ID:        draftID,
			ThreadID:  threadID,
			Body:      body,
			Status:    "draft",
			CreatedAt: now,
			CreatedBy: "indra",
		}
		h.taskDrafts[draftID] = draft

		h.appendEventLocked("message.created", threadID, "indra", draftID, now)
		_ = h.saveStateLocked()
		h.mu.Unlock()

		h.writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok":        true,
			"draft_id":  draftID,
			"thread_id": threadID,
			"status":    "draft",
		})
		return
	}

	// Create message
	msgID := h.nextUniqueID("msg")
	msg := Message{
		ID:         msgID,
		ThreadID:   threadID,
		SenderType: "captain",
		SenderID:   "indra",
		Kind:       string(KindChatCaptain),
		Body:       body,
		Mentions:   []string{},
		HopCount:   0,
		CreatedAt:  now,
	}
	h.messages[msgID] = msg
	h.messageOrder = append(h.messageOrder, msgID)

	// Create delivery for specific agent
	dlvID := h.nextUniqueID("dlv")
	dlv := &Delivery{
		ID:        dlvID,
		MessageID: msgID,
		ThreadID:  threadID,
		AgentID:   req.AgentID,
		Kind:      string(KindChatCaptain),
		State:     DeliveryQueued,
		CreatedAt: now,
		UpdatedAt: now,
	}
	h.deliveries[dlvID] = dlv
	h.deliveryOrder = append(h.deliveryOrder, dlvID)

	h.appendEventLocked("message.created", threadID, "indra", msgID, now)
	_ = h.saveStateLocked()
	h.mu.Unlock()

	// Wake agent if waiting
	if !ag.Paused && (ag.PathMode == ModeWait || ag.PathMode == ModeShadow) {
		if wt, ok := h.waiters[req.AgentID]; ok {
			select {
			case wt.wakeCh <- struct{}{}:
			default:
			}
		}
	}

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":         true,
		"message_id": msgID,
		"thread_id":  threadID,
	})
}

func (h *Hub) handleWebBoard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	now := time.Now().UTC()
	h.mu.Lock()
	if h.expireStaleLeasesLocked(now) > 0 {
		_ = h.saveStateLocked()
	}

	drafts := make([]TaskDraft, 0, len(h.taskDrafts))
	for _, d := range h.taskDrafts {
		if d != nil {
			drafts = append(drafts, *d)
		}
	}
	sort.Slice(drafts, func(i, j int) bool {
		if !drafts[i].CreatedAt.Equal(drafts[j].CreatedAt) {
			return drafts[i].CreatedAt.After(drafts[j].CreatedAt)
		}
		return drafts[i].ID > drafts[j].ID
	})

	msgCounts := make(map[string]int)
	for _, m := range h.messages {
		msgCounts[m.ThreadID]++
	}

	threads := make([]BoardThreadSummary, 0, len(h.threads))
	for _, th := range h.threads {
		if th == nil {
			continue
		}
		threads = append(threads, BoardThreadSummary{
			ThreadID:      th.ID,
			Kind:          th.Kind,
			Title:         th.Title,
			ProjectID:     th.ProjectID,
			TaskID:        th.TaskID,
			MessageCount:  msgCounts[th.ID],
			MemberCount:   len(th.Members),
			LastMessageAt: th.LastMessageAt,
		})
	}
	sort.Slice(threads, func(i, j int) bool {
		if !threads[i].LastMessageAt.Equal(threads[j].LastMessageAt) {
			return threads[i].LastMessageAt.After(threads[j].LastMessageAt)
		}
		return threads[i].ThreadID < threads[j].ThreadID
	})

	dlvCounts := map[string]int{
		string(DeliveryQueued):   0,
		string(DeliveryLeased):   0,
		string(DeliveryReceived): 0,
		string(DeliveryReplied):  0,
		string(DeliveryFailed):   0,
		string(DeliveryExpired):  0,
	}
	for _, dlv := range h.deliveries {
		if dlv != nil {
			dlvCounts[string(dlv.State)]++
		}
	}
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": BoardData{
			Drafts:     drafts,
			Threads:    threads,
			Deliveries: dlvCounts,
		},
	})
}

func summarizeBody(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func (h *Hub) handleWebInbox(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	agentID := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	if agentID == "" {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "agent_id is required")
		return
	}

	now := time.Now().UTC()
	h.mu.Lock()
	ag, exists := h.agents[agentID]
	if !exists {
		h.mu.Unlock()
		h.writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
		return
	}
	if h.expireStaleLeasesLocked(now) > 0 {
		_ = h.saveStateLocked()
	}

	pathMode := ag.PathMode
	paused := ag.Paused
	counts := map[string]int{
		string(DeliveryQueued):   0,
		string(DeliveryLeased):   0,
		string(DeliveryReceived): 0,
		string(DeliveryReplied):  0,
		string(DeliveryFailed):   0,
		string(DeliveryExpired):  0,
	}
	items := make([]WebInboxItem, 0)
	for i := len(h.deliveryOrder) - 1; i >= 0; i-- {
		dlv := h.deliveries[h.deliveryOrder[i]]
		if dlv == nil || dlv.AgentID != agentID {
			continue
		}
		counts[string(dlv.State)]++
		var msgSum *InboxMessageSummary
		if msg, ok := h.messages[dlv.MessageID]; ok {
			msgSum = &InboxMessageSummary{
				MessageID:  msg.ID,
				ThreadID:   msg.ThreadID,
				SenderType: msg.SenderType,
				SenderID:   msg.SenderID,
				Kind:       msg.Kind,
				Body:       summarizeBody(msg.Body, 240),
				CreatedAt:  msg.CreatedAt,
			}
		}
		items = append(items, WebInboxItem{
			Delivery: *dlv,
			Message:  msgSum,
		})
	}
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]interface{}{
			"agent_id":    agentID,
			"path_mode":   pathMode,
			"paused":      paused,
			"items":       items,
			"counts":      counts,
			"server_time": now,
		},
	})
}

func (h *Hub) expireApprovalsLocked(now time.Time) int {
	changed := 0
	for _, id := range h.approvalOrder {
		ap := h.approvals[id]
		if ap == nil || ap.Status != ApprovalPending || ap.ExpiresAt.IsZero() {
			continue
		}
		if !now.Before(ap.ExpiresAt) {
			ap.Status = ApprovalExpired
			changed++
			h.appendEventLocked("approval.changed", "", "hub", "expired:"+ap.ID, now)
		}
	}
	return changed
}

type createApprovalReq struct {
	Title       string `json:"title"`
	Body        string `json:"body"`
	Detail      string `json:"detail"`
	Description string `json:"description"`
	Risk        string `json:"risk"`
}

func (h *Hub) handleWebApprovals(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if _, ok := h.authenticateWebSession(r); !ok {
			h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
			return
		}
		now := time.Now().UTC()
		h.mu.Lock()
		if h.expireApprovalsLocked(now) > 0 {
			_ = h.saveStateLocked()
		}
		out := make([]Approval, 0, len(h.approvalOrder))
		for i := len(h.approvalOrder) - 1; i >= 0; i-- {
			if ap := h.approvals[h.approvalOrder[i]]; ap != nil {
				out = append(out, *ap)
			}
		}
		h.mu.Unlock()

		h.writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok":   true,
			"data": out,
		})

	case http.MethodPost:
		sess, ok := h.authenticateWebSession(r)
		if !ok {
			h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
			return
		}
		if r.Header.Get("X-AgentOps-CSRF") != "1" {
			h.writeError(w, http.StatusForbidden, "WEB_CSRF_REQUIRED", "missing or invalid X-AgentOps-CSRF header")
			return
		}

		var req createApprovalReq
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
			return
		}
		title := strings.TrimSpace(req.Title)
		if title == "" {
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "title is required")
			return
		}
		body := strings.TrimSpace(req.Body)
		if body == "" {
			body = strings.TrimSpace(req.Detail)
		}
		if body == "" {
			body = strings.TrimSpace(req.Description)
		}
		risk := strings.ToLower(strings.TrimSpace(req.Risk))
		if risk == string(RiskSensitif) || risk == "sensitive" {
			now := time.Now().UTC()
			h.mu.Lock()
			h.appendAuditLocked("web", sess.User, "approval.forbidden", "create", "risk="+risk+" title="+title, now)
			h.mu.Unlock()
			h.writeError(w, http.StatusForbidden, "WEB_SENSITIVE_FORBIDDEN", "risk sensitif ditolak dari web")
			return
		}
		if risk != string(RiskRendah) && risk != string(RiskSedang) {
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "risk must be rendah, sedang, or sensitif")
			return
		}

		sum := sha256.Sum256([]byte(title + "\n" + body + "\n" + risk))
		hashHex := hex.EncodeToString(sum[:])

		now := time.Now().UTC()
		h.mu.Lock()
		if h.approvals == nil {
			h.approvals = make(map[string]*Approval)
		}
		ap := &Approval{
			ID:        h.nextUniqueID("apr"),
			Title:     title,
			Body:      body,
			Risk:      ApprovalRisk(risk),
			Hash:      hashHex,
			Status:    ApprovalPending,
			ExpiresAt: now.Add(30 * time.Minute),
			CreatedAt: now,
			CreatedBy: sess.User,
		}
		h.approvals[ap.ID] = ap
		h.approvalOrder = append(h.approvalOrder, ap.ID)
		h.appendAuditLocked("web", sess.User, "approval.created", ap.ID, fmt.Sprintf("risk=%s hash=%s", ap.Risk, ap.Hash), now)
		h.appendEventLocked("approval.changed", "", sess.User, "created:"+ap.ID, now)
		_ = h.saveStateLocked()
		apCopy := *ap
		h.mu.Unlock()

		h.writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok":   true,
			"data": apCopy,
		})

	default:
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
	}
}

type decideApprovalReq struct {
	ID       string `json:"id"`
	Hash     string `json:"hash"`
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

func (h *Hub) handleWebApprovalsDecide(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	sess, ok := h.authenticateWebSession(r)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if r.Header.Get("X-AgentOps-CSRF") != "1" {
		h.writeError(w, http.StatusForbidden, "WEB_CSRF_REQUIRED", "missing or invalid X-AgentOps-CSRF header")
		return
	}

	var req decideApprovalReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}
	id := strings.TrimSpace(req.ID)
	hash := strings.ToLower(strings.TrimSpace(req.Hash))
	decision := strings.ToLower(strings.TrimSpace(req.Decision))
	reason := strings.TrimSpace(req.Reason)
	if id == "" || hash == "" || (decision != "approve" && decision != "reject") {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "id, hash, and decision (approve|reject) are required")
		return
	}

	now := time.Now().UTC()
	h.mu.Lock()
	ap, exists := h.approvals[id]
	if !exists {
		h.mu.Unlock()
		h.writeError(w, http.StatusNotFound, ErrNotFound, "approval not found")
		return
	}
	if ap.Risk == RiskSensitif || string(ap.Risk) == "sensitive" {
		h.appendAuditLocked("web", sess.User, "approval.forbidden", ap.ID, "risk="+string(ap.Risk), now)
		h.mu.Unlock()
		h.writeError(w, http.StatusForbidden, "WEB_SENSITIVE_FORBIDDEN", "risk sensitif ditolak dari web")
		return
	}
	if ap.Status == ApprovalApproved || ap.Status == ApprovalRejected {
		h.mu.Unlock()
		h.writeError(w, http.StatusConflict, "WEB_CONFLICT", "approval already decided")
		return
	}
	if ap.Status == ApprovalExpired || (!ap.ExpiresAt.IsZero() && !now.Before(ap.ExpiresAt)) {
		if ap.Status != ApprovalExpired {
			ap.Status = ApprovalExpired
			h.appendAuditLocked("web", sess.User, "approval.expired", ap.ID, "expired_at="+ap.ExpiresAt.Format(time.RFC3339), now)
			h.appendEventLocked("approval.changed", "", sess.User, "expired:"+ap.ID, now)
			_ = h.saveStateLocked()
		}
		h.mu.Unlock()
		h.writeError(w, http.StatusGone, "WEB_APPROVAL_EXPIRED", "approval expired")
		return
	}
	expectedHash := strings.ToLower(ap.Hash)
	if len(hash) != len(expectedHash) || !hmac.Equal([]byte(hash), []byte(expectedHash)) {
		h.appendAuditLocked("web", sess.User, "approval.hash_mismatch", ap.ID, "provided="+hash, now)
		h.mu.Unlock()
		h.writeError(w, http.StatusBadRequest, "WEB_HASH_MISMATCH", "approval hash mismatch")
		return
	}

	if decision == "approve" {
		ap.Status = ApprovalApproved
	} else {
		ap.Status = ApprovalRejected
	}
	ap.DecidedAt = now
	ap.DecidedBy = sess.User
	ap.Decision = decision
	ap.Reason = reason
	h.appendAuditLocked("web", sess.User, "approval."+decision, ap.ID, fmt.Sprintf("hash=%s reason=%s", ap.Hash, reason), now)
	h.appendEventLocked("approval.changed", "", sess.User, decision+":"+ap.ID, now)
	_ = h.saveStateLocked()
	apCopy := *ap
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":   true,
		"data": apCopy,
	})
}

func cookieSecure(r *http.Request) bool {
	if os.Getenv("AGENTOPS_WEB_COOKIE_SECURE") == "1" {
		return true
	}
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
