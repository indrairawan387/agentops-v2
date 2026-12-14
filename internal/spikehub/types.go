package spikehub

import (
	"sync"
	"time"
)

type PathMode string

const (
	ModePoll   PathMode = "poll"
	ModeShadow PathMode = "shadow"
	ModeWait   PathMode = "wait"
)

type PresenceState string

const (
	PresenceListening PresenceState = "listening"
	PresenceWorking   PresenceState = "working"
	PresenceIdle      PresenceState = "idle"
	PresenceOffline   PresenceState = "offline"
)

type DeliveryState string

const (
	DeliveryQueued   DeliveryState = "queued"
	DeliveryLeased   DeliveryState = "leased"
	DeliveryReceived DeliveryState = "received"
	DeliveryReplied  DeliveryState = "replied"
	DeliveryFailed   DeliveryState = "failed"
)

type TokenScope string

const (
	ScopeHubWait            TokenScope = "hub_wait"
	ScopeAgent              TokenScope = "agent"
	ScopeGatewayRead        TokenScope = "gateway_read"
	ScopeGatewayCaptainSend TokenScope = "gateway_captain_send"
	ScopeAdmin              TokenScope = "admin"
)

const (
	ErrUnauthenticated  = "HUB_UNAUTHENTICATED"
	ErrForbiddenScope   = "HUB_FORBIDDEN_SCOPE"
	ErrWaitReplaced     = "HUB_WAIT_REPLACED"
	ErrPaused           = "HUB_PAUSED"
	ErrModePoll         = "HUB_MODE_POLL"
	ErrRateLimited      = "HUB_RATE_LIMITED"
	ErrCapacityFull     = "HUB_CAPACITY_FULL"
	ErrNotFound         = "HUB_NOT_FOUND"
	ErrBadRequest       = "HUB_BAD_REQUEST"
	ErrMethodNotAllowed = "HUB_METHOD_NOT_ALLOWED"
)

type Config struct {
	DefaultWaitTimeout  time.Duration
	MinWaitTimeout      time.Duration
	MaxWaitTimeout      time.Duration
	LeaseDuration       time.Duration
	HeartbeatIdleTTL    time.Duration
	SSEHeartbeatPeriod  time.Duration
	MaxGlobalConns      int
	MaxWaitPerAgent     int
	MaxConnsPerIP       int
	MaxSSEPerSession    int
	ReplaceExistingWait bool
	RetryAfterSeconds   int
	TrustProxyHeaders   bool
	EventRetention      int
	TokenPepper         []byte
}

func DefaultConfig() Config {
	return Config{
		DefaultWaitTimeout:  25 * time.Second,
		MinWaitTimeout:      10 * time.Millisecond, // allows fast deterministic unit tests while default stays 25s
		MaxWaitTimeout:      30 * time.Second,
		LeaseDuration:       5 * time.Minute,
		HeartbeatIdleTTL:    90 * time.Second,
		SSEHeartbeatPeriod:  15 * time.Second,
		MaxGlobalConns:      64,
		MaxWaitPerAgent:     1,
		MaxConnsPerIP:       32,
		MaxSSEPerSession:    3,
		ReplaceExistingWait: false,
		RetryAfterSeconds:   2,
		TrustProxyHeaders:   false,
		EventRetention:      1024,
		TokenPepper:         []byte("spike-local-nonprod-pepper-only"),
	}
}

type Agent struct {
	ID              string        `json:"agent_id"`
	Name            string        `json:"name"`
	Role            string        `json:"role"`
	PathMode        PathMode      `json:"path_mode"`
	Paused          bool          `json:"paused"`
	Presence        PresenceState `json:"presence"`
	LastHeartbeatAt time.Time     `json:"last_heartbeat_at,omitempty"`
	LastChangedAt   time.Time     `json:"last_changed_at"`
	WakeCount       int64         `json:"wake_count"`
	ShadowCount     int64         `json:"shadow_count"`
}

type Message struct {
	ID        string    `json:"message_id"`
	ThreadID  string    `json:"thread_id"`
	SenderID  string    `json:"sender_id"`
	Kind      string    `json:"kind"`
	Body      string    `json:"body"`
	Mentions  []string  `json:"mentions"`
	CreatedAt time.Time `json:"created_at"`
}

type Delivery struct {
	ID             string        `json:"delivery_id"`
	MessageID      string        `json:"message_id"`
	ThreadID       string        `json:"thread_id"`
	AgentID        string        `json:"agent_id"`
	Kind           string        `json:"kind"`
	State          DeliveryState `json:"state"`
	AttemptCount   int           `json:"attempt_count"`
	LeaseExpiresAt time.Time     `json:"lease_expires_at,omitempty"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

type WaitItem struct {
	DeliveryID     string    `json:"delivery_id"`
	MessageID      string    `json:"message_id"`
	ThreadID       string    `json:"thread_id"`
	Kind           string    `json:"kind"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
}

type ShadowObservation struct {
	DeliveryID         string    `json:"delivery_id"`
	MessageID          string    `json:"message_id"`
	ThreadID           string    `json:"thread_id"`
	Kind               string    `json:"kind"`
	MessageCreatedAt   time.Time `json:"message_created_at"`
	ObservedAt         time.Time `json:"observed_at"`
	DetectionLatencyNs int64     `json:"detection_latency_ns"`
}

type WaitResponseData struct {
	Items              []WaitItem          `json:"items"`
	Shadow             bool                `json:"shadow,omitempty"`
	WakeAgent          bool                `json:"wake_agent"`
	ShadowObservations []ShadowObservation `json:"shadow_observations,omitempty"`
	ServerTime         time.Time           `json:"server_time"`
}

type Event struct {
	Seq       int64     `json:"seq"`
	Type      string    `json:"type"`
	ThreadID  string    `json:"thread_id,omitempty"`
	AgentID   string    `json:"agent_id,omitempty"`
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"created_at"`
}

type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type APIResponse struct {
	OK    bool        `json:"ok"`
	Data  interface{} `json:"data,omitempty"`
	Error *APIError   `json:"error,omitempty"`
}

type TokenCredential struct {
	TokenHash [32]byte
	Scope     TokenScope
	SubjectID string
}

type waiter struct {
	id         uint64
	agentID    string
	wakeCh     chan struct{}
	closeCh    chan struct{}
	closeCode  string
	closeHTTP  int
	closeMsg   string
	closeOnce  sync.Once
	registered time.Time
	ownsSlot   bool
}

func (w *waiter) closeWith(status int, code, msg string) {
	w.closeOnce.Do(func() {
		w.closeHTTP = status
		w.closeCode = code
		w.closeMsg = msg
		close(w.closeCh)
	})
}

type sseSubscriber struct {
	id        uint64
	sessionID string
	ch        chan Event
}

type Snapshot struct {
	Deliveries         map[string]Delivery      `json:"deliveries"`
	AgentWakeCounts    map[string]int64         `json:"agent_wake_counts"`
	AgentShadowCounts  map[string]int64         `json:"agent_shadow_counts"`
	AgentPresences     map[string]PresenceState `json:"agent_presences"`
	EventCount         int                      `json:"event_count"`
	ShadowObservations int                      `json:"shadow_observations"`
	ActiveGlobalConns  int                      `json:"active_global_conns"`
	ActiveWaiters      int                      `json:"active_waiters"`
	ActiveSSE          int                      `json:"active_sse"`
}
