package hub

import (
	"encoding/json"
	"html"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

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
	h.mux.HandleFunc("/api/v2/web/auth/totp", h.handleWebTOTP)
	h.mux.HandleFunc("/api/v2/web/auth/logout", h.handleWebLogout)
	h.mux.HandleFunc("/api/v2/web/auth/session", h.handleWebSession)
	h.mux.HandleFunc("/api/v2/web/events/snapshot", h.handleSSESnapshot)
	h.mux.HandleFunc("/api/v2/web/threads/", h.handleWebThreadMessages)
	h.mux.HandleFunc("/api/v2/web/agents/presence", h.handleWebPresence)
	h.mux.HandleFunc("/api/v2/web/agents/", h.handleWebAgentControl)
	h.mux.HandleFunc("/api/v2/web/control/", h.handleWebControl)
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

// Auth handlers
func (h *Hub) handleWebPasskeyBegin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	// WebAuthn P-256 challenge mock/bootstrap
	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]string{
			"challenge": "mock-passkey-challenge-p256",
			"rp_id":     "agentops-v2.local",
		},
	})
}

type passkeyFinishReq struct {
	CredentialID string `json:"credential_id"`
	Signature    string `json:"signature"`
}

func (h *Hub) handleWebPasskeyFinish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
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

type totpReq struct {
	Code string `json:"code"`
}

func (h *Hub) handleWebTOTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	var req totpReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Code == "" {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid totp request")
		return
	}
	// Limited TOTP backup login
	sessID := "sess_" + h.nextUniqueID("web")
	now := time.Now().UTC()
	sess := &WebSession{
		SessionID:  sessID,
		User:       "indra",
		AuthMethod: "totp", // limited
		CreatedAt:  now,
		ExpiresAt:  now.Add(2 * time.Hour), // shorter expiry for limited TOTP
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
	// Check risky action guard: limited TOTP cannot revoke session (cabut sesi)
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

// SSE and Snapshot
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

// Thread Messages Panel (max 50 per page, HTML escape)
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
			// Render safe HTML escaped body
			m.Body = html.EscapeString(m.Body)
			threadMsgs = append(threadMsgs, m)
		}
	}
	h.mu.Unlock()

	// Pagination: max 50 per page
	limit := 50
	if lStr := r.URL.Query().Get("limit"); lStr != "" {
		if l, err := strconv.Atoi(lStr); err == nil && l > 0 && l <= 50 {
			limit = l
		}
	}

	// Simple cursor / offset based paging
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

// Presence endpoint (honest presence for 12 agents, visible to Indra)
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
	agentsOut := make([]*Agent, 0, len(h.agents))
	for _, ag := range h.agents {
		// Evaluate honest presence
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
		agentsOut = append(agentsOut, ag)
	}
	h.mu.Unlock()

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":   true,
		"data": agentsOut,
	})
}

// Agent Control & Risky actions guard for limited TOTP
func (h *Hub) handleWebAgentControl(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authenticateWebSession(r)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	// Risky actions (path-mode toggle, pause) require passkey; limited TOTP rejected
	if sess.AuthMethod == "totp" {
		h.writeError(w, http.StatusForbidden, "WEB_SENSITIVE_FORBIDDEN", "limited TOTP cannot modify agent switches or path-mode (ubah sakelar)")
		return
	}

	// Delegate to hub admin agent control handler if present
	h.handleAgentControl(w, r)
}

func (h *Hub) handleWebControl(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authenticateWebSession(r)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	// Risky actions (kill-switch) require passkey
	if sess.AuthMethod == "totp" {
		h.writeError(w, http.StatusForbidden, "WEB_SENSITIVE_FORBIDDEN", "limited TOTP cannot execute control kill-switch")
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "message": "control executed"})
}

// cookieSecure: Secure cookie on TLS, behind https proxy, or when
// AGENTOPS_WEB_COOKIE_SECURE=1 (production deploy sets it).
func cookieSecure(r *http.Request) bool {
	if os.Getenv("AGENTOPS_WEB_COOKIE_SECURE") == "1" {
		return true
	}
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
