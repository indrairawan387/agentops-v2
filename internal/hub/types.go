package hub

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
	DeliveryExpired  DeliveryState = "expired"
)

type MessageKind string

const (
	KindMessage      MessageKind = "message"
	KindTask         MessageKind = "task"
	KindChatCaptain  MessageKind = "chat_captain"
	KindResult       MessageKind = "result"
	KindVerification MessageKind = "verification"
	KindAnnouncement MessageKind = "announcement"
	KindSystem       MessageKind = "system"
)

type ThreadKind string

const (
	ThreadGroup   ThreadKind = "group"
	ThreadDM      ThreadKind = "dm"
	ThreadCaptain ThreadKind = "captain"
	ThreadTask    ThreadKind = "task"
	ThreadAudit   ThreadKind = "audit"
)

type TokenScope string

const (
	ScopeHubWait            TokenScope = "hub_wait"
	ScopeAgent              TokenScope = "agent"
	ScopeGatewayRead        TokenScope = "gateway_read"
	ScopeGatewayCaptainSend TokenScope = "gateway_captain_send"
	ScopeGatewayControl     TokenScope = "gateway_control"
	ScopeSync               TokenScope = "sync"
	ScopeBot                TokenScope = "bot"
	ScopeAdmin              TokenScope = "admin"
)

const (
	ErrUnauthenticated     = "HUB_UNAUTHENTICATED"
	ErrForbiddenScope      = "HUB_FORBIDDEN_SCOPE"
	ErrCheckerVersion      = "HUB_CHECKER_VERSION"
	ErrWaitReplaced        = "HUB_WAIT_REPLACED"
	ErrModePoll            = "HUB_MODE_POLL"
	ErrLeaseExpired        = "HUB_LEASE_EXPIRED"
	ErrIdempotencyConflict = "HUB_IDEMPOTENCY_CONFLICT"
	ErrPaused              = "HUB_PAUSED"
	ErrRateLimited         = "HUB_RATE_LIMITED"
	ErrWaitCapacity        = "HUB_WAIT_CAPACITY"
	ErrNotFound            = "HUB_NOT_FOUND"
	ErrBadRequest          = "HUB_BAD_REQUEST"
	ErrMethodNotAllowed    = "HUB_METHOD_NOT_ALLOWED"
)

type Config struct {
	DefaultWaitTimeout        time.Duration
	MinWaitTimeout            time.Duration
	MaxWaitTimeout            time.Duration
	LeaseDuration             time.Duration
	MaxAttempts               int
	HeartbeatIdleTTL          time.Duration
	SSEHeartbeatPeriod        time.Duration
	MaxGlobalConns            int
	MaxWaitPerAgent           int
	MaxConnsPerIP             int
	MaxWaitReconnectPerMin    int
	MaxSSEGlobal              int
	MaxSSEPerSession          int
	ReplaceExistingWait       bool
	WaitReplacedWarnThreshold int
	WaitReplacedWarnWindow    time.Duration
	RetryAfterSeconds         int
	TrustProxyHeaders         bool
	EventRetention            int
	KeepaliveDailyLimit       int
	MinCheckerVersion         string
	RequireVersionOnWait      bool
	RequireIdempotencyKey     bool
	DataDir                   string
	StateFile                 string
	FileRoot                  string
	FilePreviewMaxBytes       int
	SearchLimit               int
	CalendarMaxEvents         int
	TokenPepper               []byte
	RemoteAddrSalt            []byte

	// V2.6 readiness/hardening knobs. These do not activate agents by
	// themselves; the rollout endpoint only records readiness labels.
	MaxRequestBodyBytes    int
	LoginRateLimitPerMin   int
	LoginRateWindow        time.Duration
	BootstrapCode          string
	TOTPSecret             []byte
	AllowTestAuth          bool
	WarmKeepCostPerWakeIDR int64
}

func DefaultConfig() Config {
	return Config{
		DefaultWaitTimeout:        25 * time.Second,
		MinWaitTimeout:            5 * time.Second,
		MaxWaitTimeout:            30 * time.Second,
		LeaseDuration:             5 * time.Minute,
		MaxAttempts:               5,
		HeartbeatIdleTTL:          90 * time.Second,
		SSEHeartbeatPeriod:        15 * time.Second,
		MaxGlobalConns:            48,
		MaxWaitPerAgent:           1,
		MaxConnsPerIP:             24,
		MaxWaitReconnectPerMin:    30,
		MaxSSEGlobal:              16,
		MaxSSEPerSession:          3,
		ReplaceExistingWait:       true,
		WaitReplacedWarnThreshold: 5,
		WaitReplacedWarnWindow:    10 * time.Minute,
		RetryAfterSeconds:         2,
		TrustProxyHeaders:         false,
		EventRetention:            4096,
		KeepaliveDailyLimit:       40,
		MinCheckerVersion:         "2.1.0",
		RequireVersionOnWait:      false,
		RequireIdempotencyKey:     true,
		FilePreviewMaxBytes:       256 * 1024,
		SearchLimit:               20,
		CalendarMaxEvents:         1000,
		MaxRequestBodyBytes:       4 << 20, // 4 MiB for every write endpoint
		LoginRateLimitPerMin:      20,
		LoginRateWindow:           time.Minute,
	}
}

// TestConfig returns a Config tuned for fast deterministic local tests (no prod secrets).
func TestConfig(dataDir string) Config {
	cfg := DefaultConfig()
	cfg.MinWaitTimeout = 10 * time.Millisecond
	cfg.DataDir = dataDir
	cfg.TokenPepper = []byte("test-local-nonprod-pepper-only")
	cfg.RemoteAddrSalt = []byte("test-local-nonprod-salt-only")
	// Explicit opt-in for the legacy test-only auth shortcut. Production
	// DefaultConfig leaves this false, so a virtual signature is never
	// accepted outside tests.
	cfg.AllowTestAuth = true
	return cfg
}

type Agent struct {
	ID                string        `json:"agent_id"`
	Name              string        `json:"name"`
	Role              string        `json:"role"`
	PathMode          PathMode      `json:"path_mode"`
	PathModeChangedBy string        `json:"path_mode_changed_by,omitempty"`
	PathModeChangedAt time.Time     `json:"path_mode_changed_at,omitempty"`
	PathModeReason    string        `json:"path_mode_reason,omitempty"`
	Paused            bool          `json:"paused"`
	Presence          PresenceState `json:"presence"`
	LastHeartbeatAt   time.Time     `json:"last_heartbeat_at,omitempty"`
	LastWaitAt        time.Time     `json:"last_wait_at,omitempty"`
	LastChangedAt     time.Time     `json:"last_changed_at"`
	CheckerVersion    string        `json:"checker_version,omitempty"`
	CheckerBinaryHash string        `json:"checker_binary_hash,omitempty"`
	WakeCount         int64         `json:"wake_count"`
	ShadowCount       int64         `json:"shadow_count"`
}

type Thread struct {
	ID            string          `json:"thread_id"`
	Kind          ThreadKind      `json:"kind"`
	Title         string          `json:"title"`
	ProjectID     string          `json:"project_id,omitempty"`
	TaskID        string          `json:"task_id,omitempty"`
	Members       map[string]bool `json:"members"`
	CreatedAt     time.Time       `json:"created_at"`
	LastMessageAt time.Time       `json:"last_message_at"`
}

type Message struct {
	ID               string    `json:"message_id"`
	ThreadID         string    `json:"thread_id"`
	SenderType       string    `json:"sender_type"`
	SenderID         string    `json:"sender_id"`
	Kind             string    `json:"kind"`
	Body             string    `json:"body"`
	Mentions         []string  `json:"mentions"`
	TaskID           string    `json:"task_id,omitempty"`
	TaskBlockHash    string    `json:"task_block_hash,omitempty"`
	ReplyToMessageID string    `json:"reply_to_message_id,omitempty"`
	HopCount         int       `json:"hop_count"`
	IdempotencyKey   string    `json:"idempotency_key,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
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
	ReceivedAt     time.Time     `json:"received_at,omitempty"`
	RepliedAt      time.Time     `json:"replied_at,omitempty"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

// WaitItem strictly contains IDs and lease expiry only — never message body.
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

type WaitSession struct {
	AgentID           string    `json:"agent_id"`
	ConnectedAt       time.Time `json:"connected_at"`
	LastHeartbeatAt   time.Time `json:"last_heartbeat_at,omitempty"`
	CheckerVersion    string    `json:"checker_version,omitempty"`
	CheckerBinaryHash string    `json:"checker_binary_hash,omitempty"`
	RemoteAddrHash    string    `json:"remote_addr_hash,omitempty"`
}

type Event struct {
	Seq       int64     `json:"seq"`
	Type      string    `json:"type"`
	ThreadID  string    `json:"thread_id,omitempty"`
	AgentID   string    `json:"agent_id,omitempty"`
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"created_at"`
}

type AuditEvent struct {
	AuditID   string    `json:"audit_id"`
	ActorType string    `json:"actor_type"`
	ActorID   string    `json:"actor_id"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	Detail    string    `json:"detail"`
	PrevHash  string    `json:"prev_hash"`
	Hash      string    `json:"hash"`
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
	CredentialID string     `json:"credential_id"`
	TokenHash    [32]byte   `json:"token_hash"`
	Scope        TokenScope `json:"scope"`
	SubjectID    string     `json:"subject_id"`
	CreatedAt    time.Time  `json:"created_at"`
	RevokedAt    time.Time  `json:"revoked_at,omitempty"`
}

type idempotencyRecord struct {
	RequestHash [32]byte
	Message     Message
	Deliveries  []Delivery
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

// TaskDraft represents a /tugas draft (not an official task)
type TaskDraft struct {
	ID        string    `json:"draft_id"`
	ThreadID  string    `json:"thread_id"`
	Body      string    `json:"body"`
	Status    string    `json:"status"` // "draft"
	CreatedAt time.Time `json:"created_at"`
	CreatedBy string    `json:"created_by"`
}

type ApprovalRisk string

const (
	RiskRendah   ApprovalRisk = "rendah"
	RiskSedang   ApprovalRisk = "sedang"
	RiskSensitif ApprovalRisk = "sensitif"
)

type ApprovalStatus string

const (
	ApprovalPending  ApprovalStatus = "pending"
	ApprovalApproved ApprovalStatus = "approved"
	ApprovalRejected ApprovalStatus = "rejected"
	ApprovalExpired  ApprovalStatus = "expired"
)

type Approval struct {
	ID        string         `json:"id"`
	Title     string         `json:"title"`
	Body      string         `json:"body,omitempty"`
	Risk      ApprovalRisk   `json:"risk"`
	Hash      string         `json:"hash"`
	Status    ApprovalStatus `json:"status"`
	ExpiresAt time.Time      `json:"expires_at"`
	CreatedAt time.Time      `json:"created_at"`
	CreatedBy string         `json:"created_by"`
	DecidedAt time.Time      `json:"decided_at,omitempty"`
	DecidedBy string         `json:"decided_by,omitempty"`
	Decision  string         `json:"decision,omitempty"`
	Reason    string         `json:"reason,omitempty"`
}

type BoardThreadSummary struct {
	ThreadID      string     `json:"thread_id"`
	Kind          ThreadKind `json:"kind"`
	Title         string     `json:"title"`
	ProjectID     string     `json:"project_id,omitempty"`
	TaskID        string     `json:"task_id,omitempty"`
	MessageCount  int        `json:"message_count"`
	MemberCount   int        `json:"member_count"`
	LastMessageAt time.Time  `json:"last_message_at"`
}

type BoardData struct {
	Drafts     []TaskDraft          `json:"drafts"`
	Threads    []BoardThreadSummary `json:"threads"`
	Deliveries map[string]int       `json:"deliveries"`
}

type InboxMessageSummary struct {
	MessageID  string    `json:"message_id"`
	ThreadID   string    `json:"thread_id"`
	SenderType string    `json:"sender_type"`
	SenderID   string    `json:"sender_id"`
	Kind       string    `json:"kind"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

type WebInboxItem struct {
	Delivery
	Message *InboxMessageSummary `json:"message,omitempty"`
}

type Snapshot struct {
	Deliveries         map[string]Delivery      `json:"deliveries"`
	AgentWakeCounts    map[string]int64         `json:"agent_wake_counts"`
	AgentShadowCounts  map[string]int64         `json:"agent_shadow_counts"`
	AgentPresences     map[string]PresenceState `json:"agent_presences"`
	AgentPathModes     map[string]PathMode      `json:"agent_path_modes"`
	EventCount         int                      `json:"event_count"`
	AuditCount         int                      `json:"audit_count"`
	ShadowObservations int                      `json:"shadow_observations"`
	ActiveGlobalConns  int                      `json:"active_global_conns"`
	ActiveWaiters      int                      `json:"active_waiters"`
	ActiveSSE          int                      `json:"active_sse"`
}

// FileEntry is a single read-only entry in the configured file root index.
// Only whitelisted text extensions and non-credential names are ever returned.
type FileEntry struct {
	Path       string    `json:"path"`
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}

// CalendarEvent is an internal calendar event. Times are stored in UTC and
// rendered as Asia/Jakarta (WIB) at the API boundary.
type CalendarEvent struct {
	ID        string    `json:"event_id"`
	Title     string    `json:"title"`
	Notes     string    `json:"notes,omitempty"`
	StartAt   time.Time `json:"start_at"`
	EndAt     time.Time `json:"end_at,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	CreatedBy string    `json:"created_by"`
}

// CalendarEventView adds explicit WIB renderings so the UI never has to guess.
type CalendarEventView struct {
	CalendarEvent
	Timezone string `json:"timezone"`
	StartWIB string `json:"start_wib"`
	EndWIB   string `json:"end_wib,omitempty"`
}

type SearchResult struct {
	Type      string    `json:"type"` // draft | message | file | audit
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Summary   string    `json:"summary"`
	ThreadID  string    `json:"thread_id,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
}

type SearchData struct {
	Query     string         `json:"query"`
	Results   []SearchResult `json:"results"`
	Counts    map[string]int `json:"counts"`
	Limit     int            `json:"limit"`
	Truncated bool           `json:"truncated"`
}

type DailyAgentReport struct {
	AgentID           string         `json:"agent_id"`
	Name              string         `json:"name"`
	MessagesSent      int            `json:"messages_sent"`
	Drafts            int            `json:"drafts"`
	Deliveries        int            `json:"deliveries"`
	DeliveriesByState map[string]int `json:"deliveries_by_state"`
	ApprovalsCreated  int            `json:"approvals_created"`
	ApprovalsDecided  int            `json:"approvals_decided"`
}

type DailyCaptainSummary struct {
	Summary          string         `json:"summary"`
	Messages         int            `json:"messages"`
	Drafts           int            `json:"drafts"`
	ApprovalsCreated int            `json:"approvals_created"`
	ApprovalsDecided int            `json:"approvals_decided"`
	PendingApprovals int            `json:"pending_approvals"`
	DeliveryCounts   map[string]int `json:"delivery_counts"`
}

type DailyReport struct {
	Date           string              `json:"date"`
	Timezone       string              `json:"timezone"`
	WindowStart    time.Time           `json:"window_start"`
	WindowEnd      time.Time           `json:"window_end"`
	WindowStartWIB string              `json:"window_start_wib"`
	WindowEndWIB   string              `json:"window_end_wib"`
	Captain        DailyCaptainSummary `json:"captain"`
	Agents         []DailyAgentReport  `json:"agents"`
	GeneratedAt    time.Time           `json:"generated_at"`
}
