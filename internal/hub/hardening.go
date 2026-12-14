package hub

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func isWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// applySecurityHeaders makes security headers consistent across the API, SSE
// streams and the embedded single-screen UI. Handlers may override a specific
// header (for example the file preview sandbox CSP) after this runs.
func (h *Hub) applySecurityHeaders(w http.ResponseWriter, r *http.Request) {
	hdr := w.Header()
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("X-Frame-Options", "DENY")
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
	hdr.Set("Cross-Origin-Opener-Policy", "same-origin")
	hdr.Set("Cross-Origin-Resource-Policy", "same-origin")
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		hdr.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		hdr.Set("Cache-Control", "no-store")
		hdr.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	} else {
		// The single-screen UI uses inline style/script and no external assets.
		hdr.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data:; connect-src 'self'; font-src 'self'; frame-ancestors 'none'; "+
				"base-uri 'none'; form-action 'self'")
	}
}

func (h *Hub) requirePasskeySession(w http.ResponseWriter, r *http.Request) (*WebSession, bool) {
	sess, ok := h.authenticateWebSession(r)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return nil, false
	}
	if sess.AuthMethod != "passkey" {
		h.writeError(w, http.StatusForbidden, "WEB_SENSITIVE_FORBIDDEN",
			"tindakan ini memerlukan sesi Passkey, bukan TOTP terbatas")
		return nil, false
	}
	return sess, true
}

func (h *Hub) requireCSRF(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-AgentOps-CSRF") != "1" {
		h.writeError(w, http.StatusForbidden, "WEB_CSRF_REQUIRED", "missing or invalid X-AgentOps-CSRF header")
		return false
	}
	return true
}

// allowLoginAttempt is a per-IP sliding-window rate limit for login/bootstrap
// endpoints. It counts attempts (not only failures) so credential stuffing is
// slowed before any verifier work happens.
func (h *Hub) allowLoginAttempt(r *http.Request, endpoint string) bool {
	limit := h.cfg.LoginRateLimitPerMin
	if limit <= 0 {
		return true
	}
	window := h.cfg.LoginRateWindow
	if window <= 0 {
		window = time.Minute
	}
	now := time.Now()
	cutoff := now.Add(-window)
	key := endpoint + "|" + h.clientIP(r)

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.loginAttempts == nil {
		h.loginAttempts = make(map[string][]time.Time)
	}
	kept := h.loginAttempts[key][:0]
	for _, ts := range h.loginAttempts[key] {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		h.loginAttempts[key] = kept
		return false
	}
	kept = append(kept, now)
	h.loginAttempts[key] = kept

	// Bound memory if many distinct IPs hit the login surface.
	if len(h.loginAttempts) > 2048 {
		for k, v := range h.loginAttempts {
			if len(v) == 0 {
				delete(h.loginAttempts, k)
			}
		}
	}
	return true
}

func (h *Hub) rejectLoginRateLimited(w http.ResponseWriter) {
	w.Header().Set("Retry-After", strconv.Itoa(60))
	h.writeError(w, http.StatusTooManyRequests, "WEB_RATE_LIMITED", "too many login attempts; retry later")
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
