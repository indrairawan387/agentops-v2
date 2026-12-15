package hub

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type AgentSeed struct {
	ID   string
	Name string
	Role string
}

func Pilot4Agents() []AgentSeed {
	return []AgentSeed{
		{ID: "camisado", Name: "Camisado", Role: "Orkestrator"},
		{ID: "pixel", Name: "Pixel", Role: "Planner"},
		{ID: "grey", Name: "Grey", Role: "Builder"},
		{ID: "arlo", Name: "Arlo", Role: "Verifier"},
	}
}

func Pool12Agents() []AgentSeed {
	return []AgentSeed{
		{ID: "camisado", Name: "Camisado", Role: "Orkestrator"},
		{ID: "pixel", Name: "Pixel", Role: "Planner"},
		{ID: "grey", Name: "Grey", Role: "Builder"},
		{ID: "arlo", Name: "Arlo", Role: "Verifier"},
		{ID: "astra", Name: "Astra", Role: "Researcher"},
		{ID: "lyra", Name: "Lyra", Role: "Infra"},
		{ID: "arka", Name: "Arka", Role: "Data"},
		{ID: "rasya", Name: "R.A.S.Y.A", Role: "UI/UX"},
		{ID: "alva", Name: "A.L.V.A", Role: "Finance"},
		{ID: "orion", Name: "O.R.I.O.N", Role: "Monitor"},
		{ID: "raven", Name: "R.A.V.E.N.", Role: "Security"},
		{ID: "zeta", Name: "Zeta", Role: "Sandbox"},
	}
}

type Hub struct {
	cfg Config
	mu  sync.Mutex

	tokens               map[[32]byte]TokenCredential
	agents               map[string]*Agent
	threads              map[string]*Thread
	messages             map[string]Message
	messageOrder         []string
	deliveries           map[string]*Delivery
	deliveryOrder        []string
	waiters              map[string]*waiter
	waitSessions         map[string]WaitSession
	sseSubs              map[uint64]*sseSubscriber
	sessions             map[string]*WebSession
	webRegistered        bool
	webBootstraps        map[string]BootstrapRecord
	webChallenges        map[string]ChallengeRecord
	webPasskeys          map[string]PasskeyCredential
	events               []Event
	audits               []AuditEvent
	shadowObs            []ShadowObservation
	shadowObservedDlv    map[string]map[string]bool
	idempotency          map[string]idempotencyRecord
	taskDrafts           map[string]*TaskDraft
	approvals            map[string]*Approval
	approvalOrder        []string
	calendarEvents       map[string]*CalendarEvent
	calendarOrder        []string
	rollout              map[string]*RolloutState
	keepaliveUsage       map[string]map[string]int // agentID -> WIB YYYY-MM-DD -> count
	warmKeepingEnabled   bool
	warmKeepingChangedAt time.Time
	warmKeepingChangedBy string
	warmKeepingReason    string
	loginAttempts        map[string][]time.Time // login endpoint|IP -> attempt timestamps
	wakeWindow           map[string][]time.Time // agentID -> wake timestamps (1h)
	reconnectWindow      map[string][]time.Time // agentID -> wait connect timestamps (1m)
	replacedWindow       map[string][]time.Time // agentID -> replaced timestamps (10m)

	activeGlobal     int
	activeSSEGlobal  int
	activePerAgent   map[string]int
	activePerIP      map[string]int
	activeSSEPerSess map[string]int

	nextSeq      int64
	nextID       uint64
	activeWaiter atomic.Int64
	activeSSE    atomic.Int64
	healthChecks atomic.Int64

	mux *http.ServeMux
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// Fallback only if CSPRNG fails, which should not occur on Linux.
		return []byte(fmt.Sprintf("fallback-%d", time.Now().UnixNano()))
	}
	return b
}

func NewHub(cfg Config) (*Hub, error) {
	if cfg.DefaultWaitTimeout <= 0 {
		cfg.DefaultWaitTimeout = 25 * time.Second
	}
	if cfg.MinWaitTimeout <= 0 {
		cfg.MinWaitTimeout = 5 * time.Second
	}
	if cfg.MaxWaitTimeout <= 0 {
		cfg.MaxWaitTimeout = 30 * time.Second
	}
	if cfg.LeaseDuration <= 0 {
		cfg.LeaseDuration = 5 * time.Minute
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 5
	}
	if cfg.HeartbeatIdleTTL <= 0 {
		cfg.HeartbeatIdleTTL = 90 * time.Second
	}
	if cfg.SSEHeartbeatPeriod <= 0 {
		cfg.SSEHeartbeatPeriod = 15 * time.Second
	}
	if cfg.MaxGlobalConns <= 0 {
		cfg.MaxGlobalConns = 48
	}
	if cfg.MaxWaitPerAgent <= 0 {
		cfg.MaxWaitPerAgent = 1
	}
	if cfg.MaxConnsPerIP <= 0 {
		cfg.MaxConnsPerIP = 24
	}
	if cfg.MaxWaitReconnectPerMin <= 0 {
		cfg.MaxWaitReconnectPerMin = 30
	}
	if cfg.MaxSSEGlobal <= 0 {
		cfg.MaxSSEGlobal = 16
	}
	if cfg.MaxSSEPerSession <= 0 {
		cfg.MaxSSEPerSession = 3
	}
	if cfg.WaitReplacedWarnThreshold <= 0 {
		cfg.WaitReplacedWarnThreshold = 5
	}
	if cfg.WaitReplacedWarnWindow <= 0 {
		cfg.WaitReplacedWarnWindow = 10 * time.Minute
	}
	if cfg.RetryAfterSeconds <= 0 {
		cfg.RetryAfterSeconds = 2
	}
	if cfg.EventRetention <= 0 {
		cfg.EventRetention = 4096
	}
	if cfg.KeepaliveDailyLimit <= 0 {
		cfg.KeepaliveDailyLimit = 40
	}
	if cfg.FilePreviewMaxBytes <= 0 {
		cfg.FilePreviewMaxBytes = 256 * 1024
	}
	if cfg.SearchLimit <= 0 {
		cfg.SearchLimit = 20
	}
	if cfg.CalendarMaxEvents <= 0 {
		cfg.CalendarMaxEvents = 1000
	}
	if cfg.MaxRequestBodyBytes <= 0 {
		cfg.MaxRequestBodyBytes = 4 << 20
	}
	if cfg.LoginRateLimitPerMin <= 0 {
		cfg.LoginRateLimitPerMin = 20
	}
	if cfg.LoginRateWindow <= 0 {
		cfg.LoginRateWindow = time.Minute
	}
	if cfg.MinCheckerVersion != "" {
		if _, err := ParseSemver(cfg.MinCheckerVersion); err != nil {
			return nil, fmt.Errorf("invalid MinCheckerVersion: %w", err)
		}
	}
	if len(cfg.TokenPepper) == 0 {
		cfg.TokenPepper = randomBytes(32)
	}
	if len(cfg.RemoteAddrSalt) == 0 {
		cfg.RemoteAddrSalt = randomBytes(16)
	}

	h := &Hub{
		cfg:               cfg,
		tokens:            make(map[[32]byte]TokenCredential),
		agents:            make(map[string]*Agent),
		threads:           make(map[string]*Thread),
		messages:          make(map[string]Message),
		deliveries:        make(map[string]*Delivery),
		waiters:           make(map[string]*waiter),
		waitSessions:      make(map[string]WaitSession),
		sseSubs:           make(map[uint64]*sseSubscriber),
		sessions:          make(map[string]*WebSession),
		shadowObservedDlv: make(map[string]map[string]bool),
		idempotency:       make(map[string]idempotencyRecord),
		taskDrafts:        make(map[string]*TaskDraft),
		approvals:         make(map[string]*Approval),
		calendarEvents:    make(map[string]*CalendarEvent),
		rollout:           make(map[string]*RolloutState),
		keepaliveUsage:    make(map[string]map[string]int),
		loginAttempts:     make(map[string][]time.Time),
		wakeWindow:        make(map[string][]time.Time),
		reconnectWindow:   make(map[string][]time.Time),
		replacedWindow:    make(map[string][]time.Time),
		activePerAgent:    make(map[string]int),
		activePerIP:       make(map[string]int),
		activeSSEPerSess:  make(map[string]int),
		mux:               http.NewServeMux(),
	}

	h.mu.Lock()
	if err := h.loadFromDiskLocked(); err != nil {
		h.mu.Unlock()
		return nil, err
	}
	h.ensureRolloutLocked()
	h.mu.Unlock()

	h.registerWebHandlers()
	h.mux.HandleFunc("/api/v2/hub/healthz", h.handleHealthz)
	h.mux.HandleFunc("/api/v2/hub/wait", h.handleWait)
	h.mux.HandleFunc("/api/v2/hub/heartbeat", h.handleHeartbeat)
	h.mux.HandleFunc("/api/v2/hub/inbox", h.handleInbox)
	h.mux.HandleFunc("/api/v2/hub/messages", h.handleMessagesRoot)
	h.mux.HandleFunc("/api/v2/hub/messages/", h.handleMessageAction)
	h.mux.HandleFunc("/api/v2/hub/threads", h.handleThreadsRoot)
	h.mux.HandleFunc("/api/v2/hub/threads/", h.handleThreadSub)
	h.mux.HandleFunc("/api/v2/hub/agents/presence", h.handlePresence)
	h.mux.HandleFunc("/api/v2/hub/agents/", h.handleAgentControl)
	h.mux.HandleFunc("/api/v2/hub/audit", h.handleAudit)
	h.mux.HandleFunc("/api/v2/hub/latency", h.handleLatency)
	h.mux.HandleFunc("/api/v2/hub/admin/min-checker-version", h.handleMinCheckerVersion)
	h.mux.HandleFunc("/api/v2/web/events/stream", h.handleSSE)

	// V2.6 readiness: rollout registry, warm-keeping, backup/restore, audit export.
	h.mux.HandleFunc("/api/v2/web/rollout", h.handleWebRollout)
	h.mux.HandleFunc("/api/v2/web/rollout/status", h.handleWebRollout)
	h.mux.HandleFunc("/api/v2/web/warm-keeping", h.handleWebWarmKeeping)
	h.mux.HandleFunc("/api/v2/web/warm-keeping/status", h.handleWebWarmKeeping)
	h.mux.HandleFunc("/api/v2/web/backup/export", h.handleWebBackupExport)
	h.mux.HandleFunc("/api/v2/web/backup/restore", h.handleWebBackupRestore)
	h.mux.HandleFunc("/api/v2/web/audit/export", h.handleWebAuditExport)

	return h, nil
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.applySecurityHeaders(w, r)
	if isWriteMethod(r.Method) && r.Body != nil {
		limit := int64(h.cfg.MaxRequestBodyBytes)
		if limit > 0 {
			if r.ContentLength > limit {
				writeError(w, http.StatusRequestEntityTooLarge, "HUB_BODY_TOO_LARGE", "request body exceeds size limit")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
	}
	h.mux.ServeHTTP(w, r)
}

func (h *Hub) hashToken(raw string) [32]byte {
	mac := hmac.New(sha256.New, h.cfg.TokenPepper)
	_, _ = mac.Write([]byte(raw))
	var out [32]byte
	copy(out[:], mac.Sum(nil))
	return out
}

func (h *Hub) hashRemoteIP(ip string) string {
	mac := hmac.New(sha256.New, h.cfg.RemoteAddrSalt)
	_, _ = mac.Write([]byte(ip))
	return hex.EncodeToString(mac.Sum(nil))[:16]
}

func (h *Hub) RegisterPilot4Agents(defaultMode PathMode) {
	for _, s := range Pilot4Agents() {
		h.AddAgent(s.ID, s.Name, s.Role, defaultMode)
	}
}

func (h *Hub) RegisterPool12Agents(defaultMode PathMode) {
	for _, s := range Pool12Agents() {
		h.AddAgent(s.ID, s.Name, s.Role, defaultMode)
	}
}

func (h *Hub) AddAgent(id, name, role string, mode PathMode) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, exists := h.agents[id]; exists {
		return
	}
	if mode == "" {
		mode = ModePoll
	}
	now := time.Now().UTC()
	h.agents[id] = &Agent{
		ID:            id,
		Name:          name,
		Role:          role,
		PathMode:      mode,
		Presence:      PresenceOffline,
		LastChangedAt: now,
	}
	_ = h.saveStateLocked()
}

func (h *Hub) RegisterToken(rawToken string, scope TokenScope, subjectID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now().UTC()
	digest := h.hashToken(rawToken)
	h.tokens[digest] = TokenCredential{
		CredentialID: h.nextUniqueID("crd"),
		TokenHash:    digest,
		Scope:        scope,
		SubjectID:    subjectID,
		CreatedAt:    now,
	}
	_ = h.saveStateLocked()
}

// RotateToken revokes active credentials for (subjectID, scope), registers newRawToken,
// and writes an audit entry without recording any secret value.
func (h *Hub) RotateToken(actorID string, scope TokenScope, subjectID, newRawToken, reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now().UTC()
	for k, cred := range h.tokens {
		if cred.Scope == scope && cred.SubjectID == subjectID && cred.RevokedAt.IsZero() {
			cred.RevokedAt = now
			h.tokens[k] = cred
		}
	}
	digest := h.hashToken(newRawToken)
	credID := h.nextUniqueID("crd")
	h.tokens[digest] = TokenCredential{
		CredentialID: credID,
		TokenHash:    digest,
		Scope:        scope,
		SubjectID:    subjectID,
		CreatedAt:    now,
	}
	h.appendAuditLocked("admin", actorID, "credential.rotate", subjectID,
		fmt.Sprintf("scope=%s credential_id=%s reason=%s", scope, credID, reason), now)
	_ = h.saveStateLocked()
}

func (h *Hub) CreateThread(id string, kind ThreadKind, title string, members []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now().UTC()
	m := make(map[string]bool, len(members))
	for _, memberID := range members {
		m[memberID] = true
	}
	h.threads[id] = &Thread{
		ID:            id,
		Kind:          kind,
		Title:         title,
		Members:       m,
		CreatedAt:     now,
		LastMessageAt: now,
	}
	_ = h.saveStateLocked()
}

func (h *Hub) SetMinCheckerVersion(minVer, actorID, reason string) error {
	if minVer != "" {
		if _, err := ParseSemver(minVer); err != nil {
			return err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	old := h.cfg.MinCheckerVersion
	h.cfg.MinCheckerVersion = minVer
	now := time.Now().UTC()
	h.appendAuditLocked("admin", actorID, "hub.min_checker_version", "checker",
		fmt.Sprintf("%s->%s reason=%s", old, minVer, reason), now)
	return nil
}

// AllowKeepaliveWake enforces the 40 wakes/agent/day WIB keepalive cap. It is
// the raw brake and deliberately does not wake anything; callers such as
// TryWarmKeepWake still need the warm-keeping switch to be on.
func (h *Hub) AllowKeepaliveWake(agentID string, now time.Time) (bool, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ok, used := h.allowKeepaliveWakeLocked(agentID, now)
	if ok {
		_ = h.saveStateLocked()
	}
	return ok, used
}

func (h *Hub) allowKeepaliveWakeLocked(agentID string, now time.Time) (bool, int) {
	// The quota resets at midnight Asia/Jakarta (WIB), not UTC.
	day := now.In(wibLocation).Format("2006-01-02")
	perDay := h.keepaliveUsage[agentID]
	if perDay == nil {
		perDay = make(map[string]int)
		h.keepaliveUsage[agentID] = perDay
	}
	used := perDay[day]
	if used >= h.cfg.KeepaliveDailyLimit {
		h.appendAuditLocked("hub", "keepalive", "keepalive.limit_reached", agentID,
			fmt.Sprintf("day_wib=%s used=%d limit=%d", day, used, h.cfg.KeepaliveDailyLimit), now)
		return false, used
	}
	perDay[day] = used + 1
	return true, used + 1
}

// ExpireStaleLeases sweeps leased deliveries past LeaseExpiresAt and re-queues if < MaxAttempts.
func (h *Hub) ExpireStaleLeases(now time.Time) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := h.expireStaleLeasesLocked(now.UTC())
	if changed > 0 {
		_ = h.saveStateLocked()
	}
	return changed
}

func (h *Hub) expireStaleLeasesLocked(now time.Time) int {
	changed := 0
	for _, dlvID := range h.deliveryOrder {
		dlv := h.deliveries[dlvID]
		if dlv == nil || dlv.State != DeliveryLeased || dlv.LeaseExpiresAt.IsZero() {
			continue
		}
		if !now.After(dlv.LeaseExpiresAt) {
			continue
		}
		changed++
		dlv.LeaseExpiresAt = time.Time{}
		dlv.UpdatedAt = now
		if dlv.AttemptCount < h.cfg.MaxAttempts {
			dlv.State = DeliveryQueued
			h.appendEventLocked("delivery.state", dlv.ThreadID, dlv.AgentID, "requeued:"+dlv.ID, now)
		} else {
			dlv.State = DeliveryExpired
			h.appendEventLocked("delivery.state", dlv.ThreadID, dlv.AgentID, "expired:"+dlv.ID, now)
		}
	}
	return changed
}

// SweepPresence evaluates heartbeat freshness and marks stale agents offline.
func (h *Hub) SweepPresence(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, ag := range h.agents {
		if _, waiting := h.waiters[id]; waiting {
			continue
		}
		if ag.Presence == PresenceWorking {
			continue
		}
		if ag.LastHeartbeatAt.IsZero() || now.Sub(ag.LastHeartbeatAt) > h.cfg.HeartbeatIdleTTL {
			if ag.Presence != PresenceOffline {
				ag.Presence = PresenceOffline
				ag.LastChangedAt = now
				h.appendEventLocked("agent.presence", "", id, "offline", now)
			}
		}
	}
}

func (h *Hub) authenticate(r *http.Request) (TokenCredential, bool) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return TokenCredential{}, false
	}
	raw := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	if raw == "" {
		return TokenCredential{}, false
	}
	digest := h.hashToken(raw)

	h.mu.Lock()
	defer h.mu.Unlock()
	for k, cred := range h.tokens {
		if hmac.Equal(k[:], digest[:]) && cred.RevokedAt.IsZero() {
			return cred, true
		}
	}
	return TokenCredential{}, false
}

func (h *Hub) HasActiveWaiter(agentID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.waiters[agentID]
	return ok
}

func (h *Hub) ActiveWaiterCount() int64 {
	return h.activeWaiter.Load()
}

func (h *Hub) ActiveSSECount() int64 {
	return h.activeSSE.Load()
}

func (h *Hub) AuditEvents() []AuditEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]AuditEvent, len(h.audits))
	copy(out, h.audits)
	return out
}

func (h *Hub) Events() []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Event, len(h.events))
	copy(out, h.events)
	return out
}

func (h *Hub) ShadowObservations() []ShadowObservation {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ShadowObservation, len(h.shadowObs))
	copy(out, h.shadowObs)
	return out
}

func (h *Hub) Snapshot() Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()

	dlvs := make(map[string]Delivery, len(h.deliveries))
	for k, v := range h.deliveries {
		dlvs[k] = *v
	}
	wakes := make(map[string]int64, len(h.agents))
	shadows := make(map[string]int64, len(h.agents))
	pres := make(map[string]PresenceState, len(h.agents))
	modes := make(map[string]PathMode, len(h.agents))
	for id, ag := range h.agents {
		wakes[id] = ag.WakeCount
		shadows[id] = ag.ShadowCount
		pres[id] = ag.Presence
		modes[id] = ag.PathMode
	}

	return Snapshot{
		Deliveries:         dlvs,
		AgentWakeCounts:    wakes,
		AgentShadowCounts:  shadows,
		AgentPresences:     pres,
		AgentPathModes:     modes,
		EventCount:         len(h.events),
		AuditCount:         len(h.audits),
		ShadowObservations: len(h.shadowObs),
		ActiveGlobalConns:  h.activeGlobal,
		ActiveWaiters:      len(h.waiters),
		ActiveSSE:          len(h.sseSubs),
	}
}

func (h *Hub) AcquireAndReleaseTestLock() {
	h.mu.Lock()
	h.mu.Unlock()
}

func (h *Hub) nextUniqueID(prefix string) string {
	h.nextID++
	return fmt.Sprintf("%s_%06d", prefix, h.nextID)
}

func (h *Hub) appendEventLocked(evType, threadID, agentID, summary string, now time.Time) Event {
	h.nextSeq++
	ev := Event{
		Seq:       h.nextSeq,
		Type:      evType,
		ThreadID:  threadID,
		AgentID:   agentID,
		Summary:   summary,
		CreatedAt: now,
	}
	h.events = append(h.events, ev)
	if len(h.events) > h.cfg.EventRetention {
		drop := len(h.events) - h.cfg.EventRetention
		h.events = append([]Event(nil), h.events[drop:]...)
	}
	for _, sub := range h.sseSubs {
		select {
		case sub.ch <- ev:
		default:
		}
	}
	return ev
}

func (h *Hub) clientIP(r *http.Request) string {
	if h.cfg.TrustProxyHeaders {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := strings.TrimSpace(parts[0]); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	return "unknown"
}

func (h *Hub) parseWaitTimeout(r *http.Request) (time.Duration, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("timeout"))
	if raw == "" {
		return h.cfg.DefaultWaitTimeout, true
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		d := time.Duration(secs) * time.Second
		if d < h.cfg.MinWaitTimeout {
			d = h.cfg.MinWaitTimeout
		}
		if d > h.cfg.MaxWaitTimeout {
			d = h.cfg.MaxWaitTimeout
		}
		return d, true
	}
	if d, err := time.ParseDuration(raw); err == nil {
		if d < h.cfg.MinWaitTimeout {
			d = h.cfg.MinWaitTimeout
		}
		if d > h.cfg.MaxWaitTimeout {
			d = h.cfg.MaxWaitTimeout
		}
		return d, true
	}
	return 0, false
}

func (h *Hub) checkCheckerVersionLocked(verStr string) (bool, string) {
	if h.cfg.MinCheckerVersion == "" {
		return true, ""
	}
	if strings.TrimSpace(verStr) == "" {
		return false, "missing checker_version"
	}
	v, err := ParseSemver(verStr)
	if err != nil {
		return false, fmt.Sprintf("invalid checker_version %q", verStr)
	}
	minV, _ := ParseSemver(h.cfg.MinCheckerVersion)
	if v.Compare(minV) < 0 {
		return false, fmt.Sprintf("checker_version %s below minimum %s", v.String(), minV.String())
	}
	return true, ""
}

func pruneWindow(ts []time.Time, cutoff time.Time) []time.Time {
	idx := 0
	for idx < len(ts) && ts[idx].Before(cutoff) {
		idx++
	}
	if idx == 0 {
		return ts
	}
	return append([]time.Time(nil), ts[idx:]...)
}

func writeJSON(w http.ResponseWriter, status int, payload APIResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, APIResponse{
		OK: false,
		Error: &APIError{
			Code:    code,
			Message: msg,
		},
	})
}

func (h *Hub) rejectForbiddenAndAudit(w http.ResponseWriter, cred TokenCredential, action, target, detail string) {
	h.mu.Lock()
	h.appendAuditLocked(string(cred.Scope), cred.SubjectID, action, target, detail, time.Now().UTC())
	h.mu.Unlock()
	writeError(w, http.StatusForbidden, ErrForbiddenScope, "forbidden scope")
}

func (h *Hub) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	n := h.healthChecks.Add(1)
	writeJSON(w, http.StatusOK, APIResponse{
		OK: true,
		Data: map[string]interface{}{
			"status":         "ok",
			"active_waiters": h.activeWaiter.Load(),
			"active_sse":     h.activeSSE.Load(),
			"checks":         n,
			"server_time":    time.Now().UTC(),
		},
	})
}

func (h *Hub) handleWait(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeHubWait {
		h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", "/api/v2/hub/wait", "scope="+string(cred.Scope))
		return
	}

	timeout, ok := h.parseWaitTimeout(r)
	if !ok {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid timeout")
		return
	}

	checkerVer := strings.TrimSpace(r.Header.Get("X-Checker-Version"))
	checkerHash := strings.TrimSpace(r.Header.Get("X-Checker-Hash"))
	ip := h.clientIP(r)
	agentID := cred.SubjectID
	now := time.Now().UTC()
	deadline := now.Add(timeout)

	h.mu.Lock()
	if checkerVer != "" || h.cfg.RequireVersionOnWait {
		if okVer, msg := h.checkCheckerVersionLocked(checkerVer); !okVer {
			h.appendAuditLocked("checker", agentID, "checker.version_rejected", "/api/v2/hub/wait", msg, now)
			h.mu.Unlock()
			writeError(w, http.StatusForbidden, ErrCheckerVersion, msg)
			return
		}
	}

	ag, exists := h.agents[agentID]
	if !exists {
		h.mu.Unlock()
		writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
		return
	}
	if ag.Paused {
		h.mu.Unlock()
		writeError(w, http.StatusLocked, ErrPaused, "agent paused")
		return
	}
	if ag.PathMode == ModePoll {
		h.mu.Unlock()
		writeError(w, http.StatusConflict, ErrModePoll, "agent path_mode is poll")
		return
	}

	// Reconnect rate limit per agent (30/min).
	if h.cfg.MaxWaitReconnectPerMin > 0 {
		win := pruneWindow(h.reconnectWindow[agentID], now.Add(-1*time.Minute))
		if len(win) >= h.cfg.MaxWaitReconnectPerMin {
			h.reconnectWindow[agentID] = win
			h.mu.Unlock()
			w.Header().Set("Retry-After", strconv.Itoa(h.cfg.RetryAfterSeconds))
			writeError(w, http.StatusTooManyRequests, ErrRateLimited, "per-agent wait reconnect rate limit reached")
			return
		}
		h.reconnectWindow[agentID] = append(win, now)
	}

	// Connection limits: Global -> Per-IP -> Per-Agent.
	if h.cfg.MaxGlobalConns > 0 && h.activeGlobal >= h.cfg.MaxGlobalConns {
		h.mu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(h.cfg.RetryAfterSeconds))
		writeError(w, http.StatusServiceUnavailable, ErrWaitCapacity, "global wait capacity reached")
		return
	}
	if h.cfg.MaxConnsPerIP > 0 && h.activePerIP[ip] >= h.cfg.MaxConnsPerIP {
		h.mu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(h.cfg.RetryAfterSeconds))
		writeError(w, http.StatusTooManyRequests, ErrRateLimited, "per-ip connection limit reached")
		return
	}
	if !h.cfg.ReplaceExistingWait && h.cfg.MaxWaitPerAgent > 0 && h.activePerAgent[agentID] >= h.cfg.MaxWaitPerAgent {
		h.mu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(h.cfg.RetryAfterSeconds))
		writeError(w, http.StatusTooManyRequests, ErrRateLimited, "per-agent wait limit reached")
		return
	}

	// Reserve slots; always released on return.
	h.activeGlobal++
	h.activePerIP[ip]++
	h.nextID++
	myID := h.nextID
	wt := &waiter{
		id:         myID,
		agentID:    agentID,
		wakeCh:     make(chan struct{}, 1),
		closeCh:    make(chan struct{}),
		registered: now,
		ownsSlot:   true,
	}

	if h.cfg.ReplaceExistingWait {
		if old := h.waiters[agentID]; old != nil {
			old.ownsSlot = false
			old.closeWith(http.StatusConflict, ErrWaitReplaced, "replaced by newer wait connection")
			delete(h.waiters, agentID)

			h.appendAuditLocked("checker", agentID, "agent.wait_replaced", agentID,
				fmt.Sprintf("old_waiter=%d new_waiter=%d", old.id, myID), now)
			repWin := pruneWindow(h.replacedWindow[agentID], now.Add(-h.cfg.WaitReplacedWarnWindow))
			repWin = append(repWin, now)
			h.replacedWindow[agentID] = repWin
			if len(repWin) > h.cfg.WaitReplacedWarnThreshold {
				h.appendAuditLocked("hub", "monitor", "agent.wait_replaced_warning", agentID,
					fmt.Sprintf("replaced_count=%d window=%s", len(repWin), h.cfg.WaitReplacedWarnWindow), now)
				h.appendEventLocked("agent.wait_replaced_warning", "", agentID,
					fmt.Sprintf("replaced %d times in %s", len(repWin), h.cfg.WaitReplacedWarnWindow), now)
			}
		} else {
			h.activePerAgent[agentID]++
		}
	} else {
		h.activePerAgent[agentID]++
	}
	h.activeWaiter.Add(1)

	ag.LastWaitAt = now
	if checkerVer != "" {
		ag.CheckerVersion = checkerVer
	}
	if checkerHash != "" {
		ag.CheckerBinaryHash = checkerHash
	}
	ws := h.waitSessions[agentID]
	ws.AgentID = agentID
	ws.ConnectedAt = now
	ws.RemoteAddrHash = h.hashRemoteIP(ip)
	if checkerVer != "" {
		ws.CheckerVersion = checkerVer
	}
	if checkerHash != "" {
		ws.CheckerBinaryHash = checkerHash
	}
	h.waitSessions[agentID] = ws

	released := false
	releaseSlots := func() {
		if released {
			return
		}
		released = true
		h.mu.Lock()
		h.activeGlobal--
		h.activePerIP[ip]--
		if h.activePerIP[ip] <= 0 {
			delete(h.activePerIP, ip)
		}
		if cur, ok := h.waiters[agentID]; ok && cur.id == myID {
			delete(h.waiters, agentID)
			if ag2, exists := h.agents[agentID]; exists && ag2.Presence == PresenceListening {
				if !ag2.LastHeartbeatAt.IsZero() && time.Since(ag2.LastHeartbeatAt) <= h.cfg.HeartbeatIdleTTL {
					ag2.Presence = PresenceIdle
				} else {
					ag2.Presence = PresenceOffline
				}
				ag2.LastChangedAt = time.Now().UTC()
			}
		}
		if wt.ownsSlot {
			wt.ownsSlot = false
			h.activePerAgent[agentID]--
			if h.activePerAgent[agentID] <= 0 {
				delete(h.activePerAgent, agentID)
			}
		}
		h.mu.Unlock()
		h.activeWaiter.Add(-1)
	}
	defer releaseSlots()

	// Expire stale leases before checking queued items.
	h.expireStaleLeasesLocked(now)

	// Check if queued deliveries already exist before blocking.
	if resp, hasResult := h.tryConsumeOrObserveLocked(ag, now); hasResult {
		h.mu.Unlock()
		writeJSON(w, http.StatusOK, APIResponse{OK: true, Data: resp})
		return
	}

	h.waiters[agentID] = wt
	if ag.PathMode == ModeWait && ag.Presence != PresenceWorking {
		ag.Presence = PresenceListening
		ag.LastChangedAt = now
		h.appendEventLocked("agent.presence", "", agentID, "listening", now)
	}
	h.mu.Unlock() // CRITICAL (S1): Never hold mutex while waiting!

	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()

	for {
		select {
		case <-wt.wakeCh:
			h.mu.Lock()
			ag2, exists := h.agents[agentID]
			if !exists {
				h.mu.Unlock()
				writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
				return
			}
			if ag2.Paused {
				h.mu.Unlock()
				writeError(w, http.StatusLocked, ErrPaused, "agent paused")
				return
			}
			if ag2.PathMode == ModePoll {
				h.mu.Unlock()
				writeError(w, http.StatusConflict, ErrModePoll, "agent switched to poll")
				return
			}
			if cur := h.waiters[agentID]; cur != wt {
				h.mu.Unlock()
				select {
				case <-wt.closeCh:
					writeError(w, wt.closeHTTP, wt.closeCode, wt.closeMsg)
				default:
					writeError(w, http.StatusConflict, ErrWaitReplaced, "waiter no longer active")
				}
				return
			}
			now2 := time.Now().UTC()
			h.expireStaleLeasesLocked(now2)
			if resp, hasResult := h.tryConsumeOrObserveLocked(ag2, now2); hasResult {
				h.mu.Unlock()
				writeJSON(w, http.StatusOK, APIResponse{OK: true, Data: resp})
				return
			}
			h.mu.Unlock()

		case <-wt.closeCh:
			writeError(w, wt.closeHTTP, wt.closeCode, wt.closeMsg)
			return

		case <-timer.C:
			writeJSON(w, http.StatusOK, APIResponse{
				OK: true,
				Data: WaitResponseData{
					Items:      []WaitItem{},
					Shadow:     false,
					WakeAgent:  false,
					ServerTime: time.Now().UTC(),
				},
			})
			return

		case <-r.Context().Done():
			return
		}
	}
}

// tryConsumeOrObserveLocked must be called with h.mu held.
func (h *Hub) tryConsumeOrObserveLocked(ag *Agent, now time.Time) (WaitResponseData, bool) {
	if ag.PathMode == ModeShadow {
		seen := h.shadowObservedDlv[ag.ID]
		if seen == nil {
			seen = make(map[string]bool)
			h.shadowObservedDlv[ag.ID] = seen
		}
		var obs []ShadowObservation
		for _, dlvID := range h.deliveryOrder {
			dlv := h.deliveries[dlvID]
			if dlv == nil || dlv.AgentID != ag.ID || dlv.State != DeliveryQueued {
				continue
			}
			if seen[dlv.ID] {
				continue
			}
			seen[dlv.ID] = true
			msg := h.messages[dlv.MessageID]
			o := ShadowObservation{
				DeliveryID:         dlv.ID,
				MessageID:          dlv.MessageID,
				ThreadID:           dlv.ThreadID,
				Kind:               dlv.Kind,
				MessageCreatedAt:   msg.CreatedAt,
				ObservedAt:         now,
				DetectionLatencyNs: now.Sub(msg.CreatedAt).Nanoseconds(),
			}
			obs = append(obs, o)
			h.shadowObs = append(h.shadowObs, o)
			ag.ShadowCount++
		}
		if len(obs) == 0 {
			return WaitResponseData{}, false
		}
		return WaitResponseData{
			Items:              []WaitItem{},
			Shadow:             true,
			WakeAgent:          false,
			ShadowObservations: obs,
			ServerTime:         now,
		}, true
	}

	for _, dlvID := range h.deliveryOrder {
		dlv := h.deliveries[dlvID]
		if dlv == nil || dlv.AgentID != ag.ID || dlv.State != DeliveryQueued {
			continue
		}
		dlv.State = DeliveryLeased
		dlv.AttemptCount++
		dlv.LeaseExpiresAt = now.Add(h.cfg.LeaseDuration)
		dlv.UpdatedAt = now

		ag.WakeCount++
		ag.Presence = PresenceWorking
		ag.LastChangedAt = now

		h.appendEventLocked("delivery.state", dlv.ThreadID, ag.ID, "leased:"+dlv.ID, now)
		h.appendEventLocked("agent.presence", "", ag.ID, "working", now)

		// Strictly IDs + lease expiry only — never message body!
		return WaitResponseData{
			Items: []WaitItem{
				{
					DeliveryID:     dlv.ID,
					MessageID:      dlv.MessageID,
					ThreadID:       dlv.ThreadID,
					Kind:           dlv.Kind,
					LeaseExpiresAt: dlv.LeaseExpiresAt,
				},
			},
			Shadow:     false,
			WakeAgent:  true,
			ServerTime: now,
		}, true
	}
	return WaitResponseData{}, false
}

type heartbeatReq struct {
	CheckerVersion    string `json:"checker_version"`
	CheckerBinaryHash string `json:"checker_binary_hash"`
}

func (h *Hub) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeHubWait && cred.Scope != ScopeAgent {
		h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", "/api/v2/hub/heartbeat", "scope="+string(cred.Scope))
		return
	}

	var req heartbeatReq
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
			return
		}
	}
	if req.CheckerVersion == "" {
		req.CheckerVersion = strings.TrimSpace(r.Header.Get("X-Checker-Version"))
	}
	if req.CheckerBinaryHash == "" {
		req.CheckerBinaryHash = strings.TrimSpace(r.Header.Get("X-Checker-Hash"))
	}

	now := time.Now().UTC()
	ip := h.clientIP(r)

	h.mu.Lock()
	if cred.Scope == ScopeHubWait || req.CheckerVersion != "" {
		if okVer, msg := h.checkCheckerVersionLocked(req.CheckerVersion); !okVer {
			h.appendAuditLocked("checker", cred.SubjectID, "checker.version_rejected", "/api/v2/hub/heartbeat", msg, now)
			h.mu.Unlock()
			writeError(w, http.StatusForbidden, ErrCheckerVersion, msg)
			return
		}
	}

	ag, exists := h.agents[cred.SubjectID]
	if !exists {
		h.mu.Unlock()
		writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
		return
	}
	ag.LastHeartbeatAt = now
	if req.CheckerVersion != "" {
		ag.CheckerVersion = req.CheckerVersion
	}
	if req.CheckerBinaryHash != "" {
		ag.CheckerBinaryHash = req.CheckerBinaryHash
	}
	if ag.Presence == PresenceOffline {
		if _, waiting := h.waiters[ag.ID]; waiting {
			ag.Presence = PresenceListening
		} else {
			ag.Presence = PresenceIdle
		}
		ag.LastChangedAt = now
	}
	ws := h.waitSessions[ag.ID]
	ws.AgentID = ag.ID
	ws.LastHeartbeatAt = now
	ws.RemoteAddrHash = h.hashRemoteIP(ip)
	if req.CheckerVersion != "" {
		ws.CheckerVersion = req.CheckerVersion
	}
	if req.CheckerBinaryHash != "" {
		ws.CheckerBinaryHash = req.CheckerBinaryHash
	}
	h.waitSessions[ag.ID] = ws

	wakeCount := ag.WakeCount
	presence := ag.Presence
	checkerVer := ag.CheckerVersion
	h.mu.Unlock()

	writeJSON(w, http.StatusOK, APIResponse{
		OK: true,
		Data: map[string]interface{}{
			"agent_id":        cred.SubjectID,
			"presence":        presence,
			"wake_count":      wakeCount,
			"checker_version": checkerVer,
			"server_time":     now,
		},
	})
}

func (h *Hub) handleInbox(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeAgent {
		h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", "/api/v2/hub/inbox", "scope="+string(cred.Scope))
		return
	}

	lease := r.URL.Query().Get("lease") == "1" || r.URL.Query().Get("lease") == "true"
	now := time.Now().UTC()

	h.mu.Lock()
	h.expireStaleLeasesLocked(now)
	ag, exists := h.agents[cred.SubjectID]
	if !exists {
		h.mu.Unlock()
		writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
		return
	}
	var items []Delivery
	for _, dlvID := range h.deliveryOrder {
		dlv := h.deliveries[dlvID]
		if dlv == nil || dlv.AgentID != ag.ID || dlv.State != DeliveryQueued {
			continue
		}
		if lease {
			dlv.State = DeliveryLeased
			dlv.AttemptCount++
			dlv.LeaseExpiresAt = now.Add(h.cfg.LeaseDuration)
			dlv.UpdatedAt = now
			ag.WakeCount++
			ag.Presence = PresenceWorking
			ag.LastChangedAt = now
			h.appendEventLocked("delivery.state", dlv.ThreadID, ag.ID, "poll_leased:"+dlv.ID, now)
		}
		items = append(items, *dlv)
	}
	h.mu.Unlock()

	if items == nil {
		items = []Delivery{}
	}
	writeJSON(w, http.StatusOK, APIResponse{
		OK: true,
		Data: map[string]interface{}{
			"items":       items,
			"server_time": now,
		},
	})
}

type postMessageReq struct {
	ThreadID         string   `json:"thread_id"`
	Kind             string   `json:"kind"`
	Body             string   `json:"body"`
	Mentions         []string `json:"mentions"`
	TaskID           string   `json:"task_id,omitempty"`
	TaskBlockHash    string   `json:"task_block_hash,omitempty"`
	ReplyToMessageID string   `json:"reply_to_message_id,omitempty"`
	HopCount         int      `json:"hop_count,omitempty"`
	WakeAnnouncement bool     `json:"wake_announcement,omitempty"`
}

func (h *Hub) handleMessagesRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeAgent && cred.Scope != ScopeGatewayCaptainSend && cred.Scope != ScopeAdmin {
		h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", "/api/v2/hub/messages", "scope="+string(cred.Scope))
		return
	}

	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if h.cfg.RequireIdempotencyKey && idemKey == "" {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "Idempotency-Key header is required")
		return
	}

	var req postMessageReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}
	if len(req.Body) > 16*1024 || len(req.Mentions) > 3 {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid message constraints")
		return
	}
	if req.HopCount < 0 || req.HopCount > 12 {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "hop_count exceeds limit")
		return
	}
	if req.Kind == "" {
		req.Kind = string(KindMessage)
	}
	if req.ThreadID == "" {
		req.ThreadID = "thr_default"
	}

	reqDigestBytes, _ := json.Marshal(req)
	reqHash := sha256.Sum256(reqDigestBytes)

	now := time.Now().UTC()
	h.mu.Lock()

	// Check idempotency key per sender.
	if idemKey != "" {
		compoundKey := cred.SubjectID + "|" + idemKey
		if prev, exists := h.idempotency[compoundKey]; exists {
			if !hmac.Equal(prev.RequestHash[:], reqHash[:]) {
				h.mu.Unlock()
				writeError(w, http.StatusConflict, ErrIdempotencyConflict, "idempotency key reused with different payload")
				return
			}
			h.mu.Unlock()
			writeJSON(w, http.StatusOK, APIResponse{
				OK: true,
				Data: map[string]interface{}{
					"message":    prev.Message,
					"deliveries": prev.Deliveries,
				},
			})
			return
		}
	}

	// Enforce S6 kind matrix.
	if errMsg := h.validateMessageKindLocked(cred, req); errMsg != "" {
		h.appendAuditLocked(string(cred.Scope), cred.SubjectID, "message.forbidden_kind", req.ThreadID, errMsg, now)
		h.mu.Unlock()
		writeError(w, http.StatusForbidden, ErrForbiddenScope, errMsg)
		return
	}

	senderType := "agent"
	if cred.Scope == ScopeGatewayCaptainSend {
		senderType = "indra"
	} else if cred.Scope == ScopeAdmin {
		senderType = "admin"
	}

	msgID := h.nextUniqueID("msg")
	msg := Message{
		ID:               msgID,
		ThreadID:         req.ThreadID,
		SenderType:       senderType,
		SenderID:         cred.SubjectID,
		Kind:             req.Kind,
		Body:             req.Body,
		Mentions:         append([]string(nil), req.Mentions...),
		TaskID:           req.TaskID,
		TaskBlockHash:    req.TaskBlockHash,
		ReplyToMessageID: req.ReplyToMessageID,
		HopCount:         req.HopCount,
		IdempotencyKey:   idemKey,
		CreatedAt:        now,
	}
	h.messages[msgID] = msg
	h.messageOrder = append(h.messageOrder, msgID)
	if th, ok := h.threads[req.ThreadID]; ok {
		th.LastMessageAt = now
	}

	var createdDeliveries []Delivery
	var toWake []*waiter
	seenMention := make(map[string]bool, len(req.Mentions))
	shouldWake := req.Kind != string(KindAnnouncement) || req.WakeAnnouncement

	if shouldWake {
		for _, targetID := range req.Mentions {
			if seenMention[targetID] {
				continue
			}
			seenMention[targetID] = true
			ag, exists := h.agents[targetID]
			if !exists {
				continue
			}
			dlvID := h.nextUniqueID("dlv")
			dlv := &Delivery{
				ID:        dlvID,
				MessageID: msgID,
				ThreadID:  req.ThreadID,
				AgentID:   targetID,
				Kind:      req.Kind,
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
	}
	if createdDeliveries == nil {
		createdDeliveries = []Delivery{}
	}

	if idemKey != "" {
		h.idempotency[cred.SubjectID+"|"+idemKey] = idempotencyRecord{
			RequestHash: reqHash,
			Message:     msg,
			Deliveries:  createdDeliveries,
		}
	}

	h.appendEventLocked("message.created", req.ThreadID, cred.SubjectID, msgID, now)
	// Hybrid ack: hub instantly signals queued per agent via SSE (zero tokens);
	// the agent hook then acks received within its 5s poll.
	for _, d := range createdDeliveries {
		h.appendEventLocked("delivery.state", d.ThreadID, d.AgentID, "queued:"+d.ID, now)
	}
	_ = h.saveStateLocked()
	h.mu.Unlock()

	for _, wt := range toWake {
		select {
		case wt.wakeCh <- struct{}{}:
		default:
		}
	}

	writeJSON(w, http.StatusOK, APIResponse{
		OK: true,
		Data: map[string]interface{}{
			"message":    msg,
			"deliveries": createdDeliveries,
		},
	})
}

func (h *Hub) validateMessageKindLocked(cred TokenCredential, req postMessageReq) string {
	th := h.threads[req.ThreadID]
	if th != nil && cred.Scope == ScopeAgent && !th.Members[cred.SubjectID] {
		return "agent is not a member of thread"
	}

	switch MessageKind(req.Kind) {
	case KindSystem:
		return "kind system cannot be sent externally"
	case KindVerification:
		if cred.Scope != ScopeAgent || cred.SubjectID != "arlo" {
			return "only arlo can send verification"
		}
		if req.TaskID == "" {
			return "verification requires task_id"
		}
		if th != nil && th.Kind != ThreadTask && th.Kind != ThreadGroup {
			return "verification invalid for thread kind"
		}
	case KindTask:
		if cred.Scope == ScopeGatewayCaptainSend {
			return "gateway cannot send official task"
		}
		if cred.Scope == ScopeAgent && cred.SubjectID != "camisado" {
			return "only camisado or admin can send official task"
		}
		if req.TaskID == "" || req.TaskBlockHash == "" {
			return "task requires task_id and task_block_hash"
		}
		if th != nil && th.Kind != ThreadTask && th.Kind != ThreadDM {
			return "task invalid for thread kind"
		}
	case KindResult:
		if cred.Scope != ScopeAgent {
			return "gateway cannot send result"
		}
		if req.TaskID == "" {
			return "result requires task_id"
		}
	case KindAnnouncement:
		if cred.Scope == ScopeAgent && cred.SubjectID != "camisado" {
			return "only indra or camisado can send announcement"
		}
	case KindChatCaptain:
		if cred.Scope != ScopeGatewayCaptainSend && cred.Scope != ScopeAgent && cred.Scope != ScopeAdmin {
			return "invalid scope for chat_captain"
		}
		if th != nil && th.Kind != ThreadCaptain {
			return "chat_captain requires captain thread"
		}
	case KindMessage:
		if cred.Scope != ScopeAgent && cred.Scope != ScopeAdmin {
			return "gateway must use chat_captain or announcement"
		}
	default:
		return "unknown message kind"
	}
	return ""
}

type ackReq struct {
	State string `json:"state"` // received | replied
}

func (h *Hub) handleMessageAction(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v2/hub/messages/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 || parts[1] != "ack" {
		writeError(w, http.StatusNotFound, ErrNotFound, "unknown message route")
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeAgent {
		h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", r.URL.Path, "scope="+string(cred.Scope))
		return
	}

	var req ackReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}
	if req.State != string(DeliveryReceived) && req.State != string(DeliveryReplied) {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "ack state must be received or replied")
		return
	}

	msgID := parts[0]
	now := time.Now().UTC()

	h.mu.Lock()
	var target *Delivery
	for _, dlvID := range h.deliveryOrder {
		dlv := h.deliveries[dlvID]
		if dlv != nil && dlv.MessageID == msgID && dlv.AgentID == cred.SubjectID {
			target = dlv
			break
		}
	}
	if target == nil {
		h.mu.Unlock()
		writeError(w, http.StatusNotFound, ErrNotFound, "delivery not found for agent")
		return
	}
	if !target.LeaseExpiresAt.IsZero() && now.After(target.LeaseExpiresAt) {
		h.expireStaleLeasesLocked(now)
		h.mu.Unlock()
		writeError(w, http.StatusConflict, ErrLeaseExpired, "lease expired")
		return
	}
	// Fast ack: queued may go straight to received (hook acks before worker wakes).
	if target.State != DeliveryQueued && target.State != DeliveryLeased && target.State != DeliveryReceived {
		h.mu.Unlock()
		writeError(w, http.StatusConflict, ErrLeaseExpired, "delivery not leased or received")
		return
	}

	if req.State == string(DeliveryReceived) {
		target.State = DeliveryReceived
		target.ReceivedAt = now
		if ag, exists := h.agents[cred.SubjectID]; exists && ag.Presence != PresenceWorking {
			ag.Presence = PresenceWorking
			ag.LastChangedAt = now
			h.appendEventLocked("agent.presence", "", cred.SubjectID, string(ag.Presence), now)
		}
	} else {
		target.State = DeliveryReplied
		target.RepliedAt = now
		if ag, exists := h.agents[cred.SubjectID]; exists && ag.Presence == PresenceWorking {
			if _, waiting := h.waiters[cred.SubjectID]; waiting {
				ag.Presence = PresenceListening
			} else if !ag.LastHeartbeatAt.IsZero() && now.Sub(ag.LastHeartbeatAt) <= h.cfg.HeartbeatIdleTTL {
				ag.Presence = PresenceIdle
			} else {
				ag.Presence = PresenceOffline
			}
			ag.LastChangedAt = now
			h.appendEventLocked("agent.presence", "", cred.SubjectID, string(ag.Presence), now)
		}
	}
	target.UpdatedAt = now
	h.appendEventLocked("delivery.state", target.ThreadID, cred.SubjectID, req.State+":"+target.ID, now)
	_ = h.saveStateLocked()
	out := *target
	h.mu.Unlock()

	writeJSON(w, http.StatusOK, APIResponse{
		OK:   true,
		Data: out,
	})
}

type createThreadReq struct {
	ThreadID string     `json:"thread_id"`
	Kind     ThreadKind `json:"kind"`
	Title    string     `json:"title"`
	Members  []string   `json:"members"`
}

func (h *Hub) handleThreadsRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeAdmin && cred.Scope != ScopeGatewayCaptainSend && !(cred.Scope == ScopeAgent && cred.SubjectID == "camisado") {
		h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", "/api/v2/hub/threads", "scope="+string(cred.Scope))
		return
	}

	var req createThreadReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}
	if req.Kind == "" {
		req.Kind = ThreadGroup
	}
	now := time.Now().UTC()
	h.mu.Lock()
	if req.ThreadID == "" {
		req.ThreadID = h.nextUniqueID("thr")
	}
	members := make(map[string]bool, len(req.Members))
	for _, m := range req.Members {
		members[m] = true
	}
	th := &Thread{
		ID:            req.ThreadID,
		Kind:          req.Kind,
		Title:         req.Title,
		Members:       members,
		CreatedAt:     now,
		LastMessageAt: now,
	}
	h.threads[th.ID] = th
	_ = h.saveStateLocked()
	h.mu.Unlock()

	writeJSON(w, http.StatusOK, APIResponse{OK: true, Data: th})
}

func (h *Hub) handleThreadSub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeAgent && cred.Scope != ScopeGatewayRead && cred.Scope != ScopeAdmin {
		h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", r.URL.Path, "scope="+string(cred.Scope))
		return
	}

	rest := strings.TrimPrefix(r.URL.Path, "/api/v2/hub/threads/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 || parts[1] != "messages" {
		writeError(w, http.StatusNotFound, ErrNotFound, "unknown thread route")
		return
	}
	threadID := parts[0]
	cursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
	limit := 50
	if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
		if parsed, err := strconv.Atoi(rawLim); err == nil && parsed > 0 && parsed <= 50 {
			limit = parsed
		}
	}

	h.mu.Lock()
	if th, exists := h.threads[threadID]; exists && cred.Scope == ScopeAgent && !th.Members[cred.SubjectID] {
		h.appendAuditLocked(string(cred.Scope), cred.SubjectID, "thread.forbidden", threadID, "not a member", time.Now().UTC())
		h.mu.Unlock()
		writeError(w, http.StatusForbidden, ErrForbiddenScope, "not a thread member")
		return
	}
	var out []Message
	pastCursor := cursor == ""
	for _, msgID := range h.messageOrder {
		if !pastCursor {
			if msgID == cursor {
				pastCursor = true
			}
			continue
		}
		m := h.messages[msgID]
		if m.ThreadID != threadID {
			continue
		}
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	h.mu.Unlock()

	if out == nil {
		out = []Message{}
	}
	nextCursor := ""
	if len(out) == limit {
		nextCursor = out[len(out)-1].ID
	}
	writeJSON(w, http.StatusOK, APIResponse{
		OK: true,
		Data: map[string]interface{}{
			"messages":    out,
			"next_cursor": nextCursor,
		},
	})
}

func (h *Hub) handlePresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	// S5: Presence only for gateway_read (Indra session) or admin; NOT checker or agent!
	if cred.Scope != ScopeGatewayRead && cred.Scope != ScopeAdmin {
		h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", "/api/v2/hub/agents/presence", "scope="+string(cred.Scope))
		return
	}

	h.mu.Lock()
	list := make([]Agent, 0, len(h.agents))
	for _, ag := range h.agents {
		list = append(list, *ag)
	}
	h.mu.Unlock()

	writeJSON(w, http.StatusOK, APIResponse{
		OK: true,
		Data: map[string]interface{}{
			"agents": list,
		},
	})
}

type pathModeReq struct {
	Mode   PathMode `json:"mode"`
	Reason string   `json:"reason"`
}

type pauseReq struct {
	Paused bool   `json:"paused"`
	Reason string `json:"reason"`
}

func (h *Hub) handleAgentControl(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/wake-state") {
		rest := strings.TrimPrefix(r.URL.Path, "/api/v2/hub/agents/")
		parts := strings.Split(strings.Trim(rest, "/"), "/")
		if len(parts) == 2 {
			h.handleWakeState(w, r, parts[0])
			return
		}
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	rest := strings.TrimPrefix(r.URL.Path, "/api/v2/hub/agents/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 {
		writeError(w, http.StatusNotFound, ErrNotFound, "unknown agent route")
		return
	}
	agentID, action := parts[0], parts[1]

	switch action {
	case "path-mode":
		// S2: path_mode changes are strictly admin-only (not gateway, checker, or agent).
		if cred.Scope != ScopeAdmin {
			h.rejectForbiddenAndAudit(w, cred, "path_mode.forbidden", agentID, "scope="+string(cred.Scope))
			return
		}
		h.executeAgentPathMode(w, r, "admin", cred.SubjectID, agentID)

	case "pause":
		if cred.Scope != ScopeAdmin && cred.Scope != ScopeGatewayControl {
			h.rejectForbiddenAndAudit(w, cred, "pause.forbidden", agentID, "scope="+string(cred.Scope))
			return
		}
		h.executeAgentPause(w, r, string(cred.Scope), cred.SubjectID, agentID)

	default:
		writeError(w, http.StatusNotFound, ErrNotFound, "unknown action")
	}
}

func (h *Hub) executeAgentPathMode(w http.ResponseWriter, r *http.Request, actorType, actorID, agentID string) {
	var req pathModeReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}
	if req.Mode != ModePoll && req.Mode != ModeShadow && req.Mode != ModeWait {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid path_mode")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "reason is required")
		return
	}

	now := time.Now().UTC()
	h.mu.Lock()
	ag, exists := h.agents[agentID]
	if !exists {
		h.mu.Unlock()
		writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
		return
	}
	oldMode := ag.PathMode
	ag.PathMode = req.Mode
	ag.PathModeChangedBy = actorID
	ag.PathModeChangedAt = now
	ag.PathModeReason = reason
	ag.LastChangedAt = now

	var toClose *waiter
	if req.Mode == ModePoll {
		if wt, ok := h.waiters[agentID]; ok {
			toClose = wt
			delete(h.waiters, agentID)
		}
		if ag.Presence == PresenceListening {
			if !ag.LastHeartbeatAt.IsZero() && now.Sub(ag.LastHeartbeatAt) <= h.cfg.HeartbeatIdleTTL {
				ag.Presence = PresenceIdle
			} else {
				ag.Presence = PresenceOffline
			}
		}
	}

	auditEv := h.appendAuditLocked(actorType, actorID, "agent.path_mode", agentID,
		fmt.Sprintf("%s->%s reason=%s", oldMode, req.Mode, reason), now)
	h.appendEventLocked("agent.path_mode", "", agentID, fmt.Sprintf("%s->%s", oldMode, req.Mode), now)
	_ = h.saveStateLocked()
	h.mu.Unlock()

	if toClose != nil {
		toClose.closeWith(http.StatusConflict, ErrModePoll, "rolled back to poll")
	}
	writeJSON(w, http.StatusOK, APIResponse{
		OK: true,
		Data: map[string]interface{}{
			"agent_id":  agentID,
			"old_mode":  oldMode,
			"path_mode": req.Mode,
			"reason":    reason,
			"audit_id":  auditEv.AuditID,
		},
	})
}

func (h *Hub) executeAgentPause(w http.ResponseWriter, r *http.Request, actorType, actorID, agentID string) {
	var req pauseReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}

	now := time.Now().UTC()
	h.mu.Lock()
	ag, exists := h.agents[agentID]
	if !exists {
		h.mu.Unlock()
		writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
		return
	}
	ag.Paused = req.Paused
	ag.LastChangedAt = now
	var toClose *waiter
	if req.Paused {
		if wt, ok := h.waiters[agentID]; ok {
			toClose = wt
			delete(h.waiters, agentID)
		}
		if !ag.LastHeartbeatAt.IsZero() && now.Sub(ag.LastHeartbeatAt) <= h.cfg.HeartbeatIdleTTL {
			ag.Presence = PresenceIdle
		} else {
			ag.Presence = PresenceOffline
		}
	}
	h.appendAuditLocked(actorType, actorID, "agent.pause", agentID,
		fmt.Sprintf("paused=%v reason=%s", req.Paused, strings.TrimSpace(req.Reason)), now)
	h.appendEventLocked("agent.pause", "", agentID, fmt.Sprintf("paused=%v", req.Paused), now)
	_ = h.saveStateLocked()
	h.mu.Unlock()

	if toClose != nil {
		toClose.closeWith(http.StatusLocked, ErrPaused, "agent paused")
	}
	writeJSON(w, http.StatusOK, APIResponse{
		OK:   true,
		Data: map[string]interface{}{"agent_id": agentID, "paused": req.Paused},
	})
}

func (h *Hub) handleAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeAdmin {
		h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", "/api/v2/hub/audit", "scope="+string(cred.Scope))
		return
	}

	h.mu.Lock()
	list := make([]AuditEvent, len(h.audits))
	copy(list, h.audits)
	h.mu.Unlock()

	writeJSON(w, http.StatusOK, APIResponse{
		OK: true,
		Data: map[string]interface{}{
			"events": list,
		},
	})
}

type minVersionReq struct {
	MinCheckerVersion string `json:"min_checker_version"`
	Reason            string `json:"reason"`
}

func (h *Hub) handleMinCheckerVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeAdmin {
		h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", r.URL.Path, "scope="+string(cred.Scope))
		return
	}
	var req minVersionReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}
	if err := h.SetMinCheckerVersion(req.MinCheckerVersion, cred.SubjectID, req.Reason); err != nil {
		writeError(w, http.StatusBadRequest, ErrBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, APIResponse{
		OK:   true,
		Data: map[string]interface{}{"min_checker_version": req.MinCheckerVersion},
	})
}

func (h *Hub) handleSSE(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}

	// Accept web session cookie OR gateway token (read/admin)
	sess, hasWebSession := h.authenticateWebSession(r)
	var cred TokenCredential
	var hasToken bool
	if !hasWebSession {
		cred, hasToken = h.authenticate(r)
	}
	if !hasWebSession && !hasToken {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	if hasToken {
		if cred.Scope != ScopeGatewayRead && cred.Scope != ScopeAdmin {
			h.rejectForbiddenAndAudit(w, cred, "auth.forbidden", "/api/v2/web/events/stream", "scope="+string(cred.Scope))
			return
		}
	}
	// Web session valid -> stream allowed, sessID from session

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "HUB_STREAM_UNSUPPORTED", "streaming unsupported")
		return
	}

	ip := h.clientIP(r)
	sessID := cred.SubjectID
	if hasWebSession {
		sessID = sess.SessionID
	}

	var lastSeq int64
	var lastSeqProvided bool
	// Accept Last-Event-ID from header OR query parameter last_event_id
	if rawLast := strings.TrimSpace(r.Header.Get("Last-Event-ID")); rawLast != "" {
		if parsed, err := strconv.ParseInt(rawLast, 10, 64); err == nil {
			lastSeq = parsed
			lastSeqProvided = true
		}
	}
	if !lastSeqProvided {
		if rawQuery := strings.TrimSpace(r.URL.Query().Get("last_event_id")); rawQuery != "" {
			if parsed, err := strconv.ParseInt(rawQuery, 10, 64); err == nil {
				lastSeq = parsed
				lastSeqProvided = true
			}
		}
	}

	h.mu.Lock()
	if h.cfg.MaxGlobalConns > 0 && h.activeGlobal >= h.cfg.MaxGlobalConns {
		h.mu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(h.cfg.RetryAfterSeconds))
		writeError(w, http.StatusServiceUnavailable, ErrWaitCapacity, "global capacity reached")
		return
	}
	if h.cfg.MaxSSEGlobal > 0 && h.activeSSEGlobal >= h.cfg.MaxSSEGlobal {
		h.mu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(h.cfg.RetryAfterSeconds))
		writeError(w, http.StatusServiceUnavailable, ErrWaitCapacity, "global sse capacity reached")
		return
	}
	if h.cfg.MaxConnsPerIP > 0 && h.activePerIP[ip] >= h.cfg.MaxConnsPerIP {
		h.mu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(h.cfg.RetryAfterSeconds))
		writeError(w, http.StatusTooManyRequests, ErrRateLimited, "per-ip limit reached")
		return
	}
	if h.cfg.MaxSSEPerSession > 0 && h.activeSSEPerSess[sessID] >= h.cfg.MaxSSEPerSession {
		h.mu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(h.cfg.RetryAfterSeconds))
		writeError(w, http.StatusTooManyRequests, ErrRateLimited, "per-session sse limit reached")
		return
	}

	h.activeGlobal++
	h.activeSSEGlobal++
	h.activePerIP[ip]++
	h.activeSSEPerSess[sessID]++
	h.nextID++
	subID := h.nextID
	sub := &sseSubscriber{
		id:        subID,
		sessionID: sessID,
		ch:        make(chan Event, 64),
	}
	h.sseSubs[subID] = sub
	h.activeSSE.Add(1)

	var replay []Event
	if lastSeqProvided {
		for _, ev := range h.events {
			if ev.Seq > lastSeq {
				replay = append(replay, ev)
			}
		}
	}
	h.mu.Unlock() // CRITICAL: unlock before flushing/streaming!

	defer func() {
		h.mu.Lock()
		delete(h.sseSubs, subID)
		h.activeGlobal--
		h.activeSSEGlobal--
		h.activePerIP[ip]--
		if h.activePerIP[ip] <= 0 {
			delete(h.activePerIP, ip)
		}
		h.activeSSEPerSess[sessID]--
		if h.activeSSEPerSess[sessID] <= 0 {
			delete(h.activeSSEPerSess, sessID)
		}
		h.mu.Unlock()
		h.activeSSE.Add(-1)
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // Disable nginx buffer for true SSE
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	// Native EventSource reconnects itself; retry controls the backoff and the
	// browser re-sends Last-Event-ID on reconnect (header handled above).
	_, _ = fmt.Fprintf(w, ": connected\nretry: 3000\n\n")
	flusher.Flush()

	writeSSEEvent := func(ev Event) bool {
		b, err := json.Marshal(ev)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, b); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	for _, ev := range replay {
		if ev.Seq <= lastSeq {
			continue
		}
		if !writeSSEEvent(ev) {
			return
		}
		lastSeq = ev.Seq
	}

	hb := time.NewTicker(h.cfg.SSEHeartbeatPeriod)
	defer hb.Stop()

	for {
		select {
		case ev := <-sub.ch:
			if ev.Seq <= lastSeq {
				continue
			}
			if !writeSSEEvent(ev) {
				return
			}
			lastSeq = ev.Seq
		case <-hb.C:
			if _, err := fmt.Fprintf(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}
