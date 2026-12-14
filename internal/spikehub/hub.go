package spikehub

import (
	"crypto/hmac"
	"crypto/sha256"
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

type Hub struct {
	cfg Config
	mu  sync.Mutex

	tokens            map[[32]byte]TokenCredential
	agents            map[string]*Agent
	messages          map[string]Message
	deliveries        map[string]*Delivery
	deliveryOrder     []string
	waiters           map[string]*waiter
	sseSubs           map[uint64]*sseSubscriber
	events            []Event
	shadowObs         []ShadowObservation
	shadowObservedDlv map[string]map[string]bool // agentID -> deliveryID -> observed

	activeGlobal     int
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

func NewHub(cfg Config) *Hub {
	if cfg.DefaultWaitTimeout <= 0 {
		cfg.DefaultWaitTimeout = 25 * time.Second
	}
	if cfg.MinWaitTimeout <= 0 {
		cfg.MinWaitTimeout = 10 * time.Millisecond
	}
	if cfg.MaxWaitTimeout <= 0 {
		cfg.MaxWaitTimeout = 30 * time.Second
	}
	if cfg.LeaseDuration <= 0 {
		cfg.LeaseDuration = 5 * time.Minute
	}
	if cfg.HeartbeatIdleTTL <= 0 {
		cfg.HeartbeatIdleTTL = 90 * time.Second
	}
	if cfg.SSEHeartbeatPeriod <= 0 {
		cfg.SSEHeartbeatPeriod = 15 * time.Second
	}
	if cfg.RetryAfterSeconds <= 0 {
		cfg.RetryAfterSeconds = 2
	}
	if cfg.EventRetention <= 0 {
		cfg.EventRetention = 1024
	}
	if len(cfg.TokenPepper) == 0 {
		cfg.TokenPepper = []byte("spike-local-nonprod-pepper-only")
	}

	h := &Hub{
		cfg:               cfg,
		tokens:            make(map[[32]byte]TokenCredential),
		agents:            make(map[string]*Agent),
		messages:          make(map[string]Message),
		deliveries:        make(map[string]*Delivery),
		waiters:           make(map[string]*waiter),
		sseSubs:           make(map[uint64]*sseSubscriber),
		shadowObservedDlv: make(map[string]map[string]bool),
		activePerAgent:    make(map[string]int),
		activePerIP:       make(map[string]int),
		activeSSEPerSess:  make(map[string]int),
		mux:               http.NewServeMux(),
	}

	h.mux.HandleFunc("/api/v2/hub/healthz", h.handleHealthz)
	h.mux.HandleFunc("/api/v2/hub/wait", h.handleWait)
	h.mux.HandleFunc("/api/v2/hub/heartbeat", h.handleHeartbeat)
	h.mux.HandleFunc("/api/v2/hub/inbox", h.handleInbox)
	h.mux.HandleFunc("/api/v2/hub/messages", h.handleMessages)
	h.mux.HandleFunc("/api/v2/hub/agents/presence", h.handlePresence)
	h.mux.HandleFunc("/api/v2/hub/agents/", h.handleAgentControl)
	h.mux.HandleFunc("/api/v2/web/events/stream", h.handleSSE)

	return h
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Hub) hashToken(raw string) [32]byte {
	mac := hmac.New(sha256.New, h.cfg.TokenPepper)
	_, _ = mac.Write([]byte(raw))
	var out [32]byte
	copy(out[:], mac.Sum(nil))
	return out
}

func (h *Hub) AddAgent(id, name, role string, mode PathMode) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now().UTC()
	h.agents[id] = &Agent{
		ID:            id,
		Name:          name,
		Role:          role,
		PathMode:      mode,
		Presence:      PresenceOffline,
		LastChangedAt: now,
	}
}

func (h *Hub) RegisterToken(rawToken string, scope TokenScope, subjectID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	digest := h.hashToken(rawToken)
	h.tokens[digest] = TokenCredential{
		TokenHash: digest,
		Scope:     scope,
		SubjectID: subjectID,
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
		if hmac.Equal(k[:], digest[:]) {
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
	for id, ag := range h.agents {
		wakes[id] = ag.WakeCount
		shadows[id] = ag.ShadowCount
		pres[id] = ag.Presence
	}

	return Snapshot{
		Deliveries:         dlvs,
		AgentWakeCounts:    wakes,
		AgentShadowCounts:  shadows,
		AgentPresences:     pres,
		EventCount:         len(h.events),
		ShadowObservations: len(h.shadowObs),
		ActiveGlobalConns:  h.activeGlobal,
		ActiveWaiters:      len(h.waiters),
		ActiveSSE:          len(h.sseSubs),
	}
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

// AcquireAndReleaseTestLock is used by concurrency tests to verify wait handlers
// never hold h.mu while long-polling.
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
			// Slow SSE consumer drops non-blockingly; never blocks hub mutex.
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
	// Support both seconds (e.g. "25") and Go duration strings (e.g. "150ms") for local testing.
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

func (h *Hub) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	// Intentionally lock-free so hanging waits/SSE can never delay healthz.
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
		writeError(w, http.StatusForbidden, ErrForbiddenScope, "forbidden scope")
		return
	}

	timeout, ok := h.parseWaitTimeout(r)
	if !ok {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid timeout")
		return
	}
	ip := h.clientIP(r)
	agentID := cred.SubjectID
	deadline := time.Now().Add(timeout)

	h.mu.Lock()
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

	// Enforce connection limits: Global -> Per-IP -> Per-Agent.
	if h.cfg.MaxGlobalConns > 0 && h.activeGlobal >= h.cfg.MaxGlobalConns {
		h.mu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(h.cfg.RetryAfterSeconds))
		writeError(w, http.StatusServiceUnavailable, ErrCapacityFull, "global wait capacity reached")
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
	myID := h.nextID + 1
	h.nextID = myID
	wt := &waiter{
		id:         myID,
		agentID:    agentID,
		wakeCh:     make(chan struct{}, 1),
		closeCh:    make(chan struct{}),
		registered: time.Now().UTC(),
		ownsSlot:   true,
	}
	if h.cfg.ReplaceExistingWait {
		if old := h.waiters[agentID]; old != nil {
			old.ownsSlot = false
			old.closeWith(http.StatusConflict, ErrWaitReplaced, "replaced by newer wait connection")
			delete(h.waiters, agentID)
		} else {
			h.activePerAgent[agentID]++
		}
	} else {
		h.activePerAgent[agentID]++
	}
	h.activeWaiter.Add(1)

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
				if time.Since(ag2.LastHeartbeatAt) <= h.cfg.HeartbeatIdleTTL {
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

	// Check if there is already queued work before blocking.
	now := wt.registered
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
			if resp, hasResult := h.tryConsumeOrObserveLocked(ag2, time.Now().UTC()); hasResult {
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
		// S2 FIX: Shadow mode MUST NOT mutate delivery state, attempt_count, lease, or wakeCount.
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

	// Normal wait mode: atomically lease oldest queued delivery for this agent.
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
		writeError(w, http.StatusForbidden, ErrForbiddenScope, "forbidden scope")
		return
	}

	now := time.Now().UTC()
	h.mu.Lock()
	ag, exists := h.agents[cred.SubjectID]
	if !exists {
		h.mu.Unlock()
		writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
		return
	}
	ag.LastHeartbeatAt = now
	if ag.Presence == PresenceOffline {
		if _, waiting := h.waiters[ag.ID]; waiting {
			ag.Presence = PresenceListening
		} else {
			ag.Presence = PresenceIdle
		}
		ag.LastChangedAt = now
	}
	// Note: Heartbeat NEVER wakes any waiting checker or increments WakeCount.
	wakeCount := ag.WakeCount
	presence := ag.Presence
	h.mu.Unlock()

	writeJSON(w, http.StatusOK, APIResponse{
		OK: true,
		Data: map[string]interface{}{
			"agent_id":    cred.SubjectID,
			"presence":    presence,
			"wake_count":  wakeCount,
			"server_time": now,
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
		writeError(w, http.StatusForbidden, ErrForbiddenScope, "forbidden scope")
		return
	}

	lease := r.URL.Query().Get("lease") == "1" || r.URL.Query().Get("lease") == "true"
	now := time.Now().UTC()

	h.mu.Lock()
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
	ThreadID string   `json:"thread_id"`
	Kind     string   `json:"kind"`
	Body     string   `json:"body"`
	Mentions []string `json:"mentions"`
}

func (h *Hub) handleMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeAgent && cred.Scope != ScopeGatewayCaptainSend {
		writeError(w, http.StatusForbidden, ErrForbiddenScope, "forbidden scope")
		return
	}

	var req postMessageReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
		return
	}
	if len(req.Body) > 16*1024 || len(req.Mentions) == 0 || len(req.Mentions) > 3 {
		writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid message constraints")
		return
	}
	if req.Kind == "" {
		req.Kind = "message"
	}
	if req.ThreadID == "" {
		req.ThreadID = "thr_default"
	}

	now := time.Now().UTC()
	h.mu.Lock()
	msgID := h.nextUniqueID("msg")
	msg := Message{
		ID:        msgID,
		ThreadID:  req.ThreadID,
		SenderID:  cred.SubjectID,
		Kind:      req.Kind,
		Body:      req.Body,
		Mentions:  append([]string(nil), req.Mentions...),
		CreatedAt: now,
	}
	h.messages[msgID] = msg

	var createdDeliveries []Delivery
	var toWake []*waiter
	for _, targetID := range req.Mentions {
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

	h.appendEventLocked("message.created", req.ThreadID, cred.SubjectID, msgID, now)
	h.mu.Unlock()

	// Wake outside mutex with buffered non-blocking send.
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
	if cred.Scope != ScopeGatewayRead && cred.Scope != ScopeAdmin && cred.Scope != ScopeAgent {
		writeError(w, http.StatusForbidden, ErrForbiddenScope, "forbidden scope")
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
	Mode PathMode `json:"mode"`
}

type pauseReq struct {
	Paused bool `json:"paused"`
}

func (h *Hub) handleAgentControl(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusForbidden, ErrForbiddenScope, "forbidden scope")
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
		var req pathModeReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
			return
		}
		if req.Mode != ModePoll && req.Mode != ModeShadow && req.Mode != ModeWait {
			writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid path_mode")
			return
		}

		h.mu.Lock()
		ag, exists := h.agents[agentID]
		if !exists {
			h.mu.Unlock()
			writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
			return
		}
		ag.PathMode = req.Mode
		ag.LastChangedAt = time.Now().UTC()
		var toClose *waiter
		if req.Mode == ModePoll {
			if wt, ok := h.waiters[agentID]; ok {
				toClose = wt
				delete(h.waiters, agentID)
			}
		}
		h.appendEventLocked("agent.path_mode", "", agentID, string(req.Mode), ag.LastChangedAt)
		h.mu.Unlock()

		if toClose != nil {
			toClose.closeWith(http.StatusConflict, ErrModePoll, "rolled back to poll")
		}
		writeJSON(w, http.StatusOK, APIResponse{
			OK:   true,
			Data: map[string]interface{}{"agent_id": agentID, "path_mode": req.Mode},
		})

	case "pause":
		var req pauseReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid json")
			return
		}

		h.mu.Lock()
		ag, exists := h.agents[agentID]
		if !exists {
			h.mu.Unlock()
			writeError(w, http.StatusNotFound, ErrNotFound, "agent not found")
			return
		}
		ag.Paused = req.Paused
		ag.LastChangedAt = time.Now().UTC()
		var toClose *waiter
		if req.Paused {
			if wt, ok := h.waiters[agentID]; ok {
				toClose = wt
				delete(h.waiters, agentID)
			}
			ag.Presence = PresenceIdle
		}
		h.appendEventLocked("agent.pause", "", agentID, fmt.Sprintf("paused=%v", req.Paused), ag.LastChangedAt)
		h.mu.Unlock()

		if toClose != nil {
			toClose.closeWith(http.StatusLocked, ErrPaused, "agent paused")
		}
		writeJSON(w, http.StatusOK, APIResponse{
			OK:   true,
			Data: map[string]interface{}{"agent_id": agentID, "paused": req.Paused},
		})

	default:
		writeError(w, http.StatusNotFound, ErrNotFound, "unknown action")
	}
}

func (h *Hub) handleSSE(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	cred, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}
	if cred.Scope != ScopeGatewayRead && cred.Scope != ScopeAdmin {
		writeError(w, http.StatusForbidden, ErrForbiddenScope, "forbidden scope")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "HUB_STREAM_UNSUPPORTED", "streaming unsupported")
		return
	}

	ip := h.clientIP(r)
	sessID := cred.SubjectID

	var lastSeq int64
	if rawLast := strings.TrimSpace(r.Header.Get("Last-Event-ID")); rawLast != "" {
		if parsed, err := strconv.ParseInt(rawLast, 10, 64); err == nil {
			lastSeq = parsed
		}
	}

	h.mu.Lock()
	if h.cfg.MaxGlobalConns > 0 && h.activeGlobal >= h.cfg.MaxGlobalConns {
		h.mu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(h.cfg.RetryAfterSeconds))
		writeError(w, http.StatusServiceUnavailable, ErrCapacityFull, "global capacity reached")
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
	if lastSeq > 0 {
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
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, ": connected\n\n")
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
