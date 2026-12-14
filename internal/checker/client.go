package checker

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentops-v2-spike/internal/hub"
)

var (
	ErrFatalAuth       = errors.New("checker authentication/scope rejected")
	ErrVersionRejected = errors.New("checker version rejected by hub")
	ErrWaitReplaced    = errors.New("checker wait replaced by newer connection")
	ErrModePoll        = errors.New("agent switched to poll mode")
)

type EventKind string

const (
	EventHeartbeat        EventKind = "heartbeat"
	EventWake             EventKind = "wake"
	EventWakeDeduplicated EventKind = "wake_deduplicated"
	EventShadowObserved   EventKind = "shadow_observed"
	EventTimeout          EventKind = "timeout"
	EventRetryAfter       EventKind = "retry_after"
	EventBackoff          EventKind = "backoff"
	EventWaitReplaced     EventKind = "wait_replaced"
	EventModePoll         EventKind = "mode_poll"
	EventPaused           EventKind = "paused"
	EventVersionRejected  EventKind = "version_rejected"
	EventFatalAuth        EventKind = "fatal_auth"
)

type ClientEvent struct {
	Kind       EventKind
	StatusCode int
	Code       string
	Detail     string
	Delay      time.Duration
	Item       *hub.WaitItem
}

type Config struct {
	HubURL             string
	AgentID            string
	Token              string
	Version            string
	BinaryHash         string
	WaitTimeout        time.Duration
	HeartbeatInterval  time.Duration
	ReconnectJitterMax time.Duration
	BackoffSteps       []time.Duration
	StopOnReplaced     bool
	StopOnModePoll     bool
	HTTPClient         *http.Client
	WakeHandler        func(ctx context.Context, item hub.WaitItem) error
	OnEvent            func(ev ClientEvent)
}

func DefaultConfig() Config {
	return Config{
		Version:            Version,
		WaitTimeout:        25 * time.Second,
		HeartbeatInterval:  30 * time.Second,
		ReconnectJitterMax: 1 * time.Second,
		BackoffSteps: []time.Duration{
			1 * time.Second,
			2 * time.Second,
			5 * time.Second,
			10 * time.Second,
			30 * time.Second,
			60 * time.Second,
		},
		StopOnReplaced: true,
		StopOnModePoll: false,
	}
}

// String redacts Token to guarantee secrets never leak in logs.
func (c Config) String() string {
	return fmt.Sprintf("CheckerConfig{HubURL:%q, AgentID:%q, Version:%q, WaitTimeout:%v, Token:[REDACTED]}",
		c.HubURL, c.AgentID, c.Version, c.WaitTimeout)
}

type Client struct {
	cfg        Config
	httpClient *http.Client

	mu        sync.Mutex
	seenLease map[string]time.Time
	seenOrder []string
}

func NewClient(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.HubURL) == "" {
		return nil, fmt.Errorf("HubURL is required")
	}
	if strings.TrimSpace(cfg.AgentID) == "" {
		return nil, fmt.Errorf("AgentID is required")
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, fmt.Errorf("Token is required")
	}
	if cfg.Version == "" {
		cfg.Version = Version
	}
	if _, err := ValidateSemver(cfg.Version); err != nil {
		return nil, fmt.Errorf("invalid checker version: %w", err)
	}
	if cfg.WaitTimeout <= 0 {
		cfg.WaitTimeout = 25 * time.Second
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = 30 * time.Second
	}
	if cfg.ReconnectJitterMax < 0 {
		cfg.ReconnectJitterMax = 0
	}
	if len(cfg.BackoffSteps) == 0 {
		cfg.BackoffSteps = DefaultConfig().BackoffSteps
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{
			Timeout: cfg.WaitTimeout + 15*time.Second,
		}
	}
	return &Client{
		cfg:        cfg,
		httpClient: hc,
		seenLease:  make(map[string]time.Time),
	}, nil
}

func (c *Client) emit(ev ClientEvent) {
	if c.cfg.OnEvent != nil {
		c.cfg.OnEvent(ev)
	}
}

func (c *Client) randomJitter(max time.Duration) time.Duration {
	if max <= 0 {
		return 0
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return max / 2
	}
	v := binary.LittleEndian.Uint64(b[:])
	return time.Duration(v % uint64(max))
}

func (c *Client) markLeaseSeen(item hub.WaitItem) bool {
	key := item.DeliveryID + "|" + item.LeaseExpiresAt.UTC().Format(time.RFC3339Nano)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.seenLease[key]; exists {
		return false // duplicate delivery+lease
	}
	c.seenLease[key] = time.Now().UTC()
	c.seenOrder = append(c.seenOrder, key)
	if len(c.seenOrder) > 4096 {
		oldest := c.seenOrder[0]
		c.seenOrder = c.seenOrder[1:]
		delete(c.seenLease, oldest)
	}
	return true
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) SendHeartbeat(ctx context.Context) error {
	body, _ := json.Marshal(map[string]string{
		"checker_version":     c.cfg.Version,
		"checker_binary_hash": c.cfg.BinaryHash,
	})
	endpoint := strings.TrimRight(c.cfg.HubURL, "/") + "/api/v2/hub/heartbeat"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Checker-Version", c.cfg.Version)
	if c.cfg.BinaryHash != "" {
		req.Header.Set("X-Checker-Hash", c.cfg.BinaryHash)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))

	if resp.StatusCode == http.StatusOK {
		c.emit(ClientEvent{Kind: EventHeartbeat, StatusCode: resp.StatusCode})
		return nil
	}

	var parsed hub.APIResponse
	_ = json.Unmarshal(raw, &parsed)
	code := ""
	msg := string(raw)
	if parsed.Error != nil {
		code = parsed.Error.Code
		msg = parsed.Error.Message
	}

	if code == hub.ErrCheckerVersion {
		c.emit(ClientEvent{Kind: EventVersionRejected, StatusCode: resp.StatusCode, Code: code, Detail: msg})
		return fmt.Errorf("%w: %s (%s)", ErrVersionRejected, code, msg)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		c.emit(ClientEvent{Kind: EventFatalAuth, StatusCode: resp.StatusCode, Code: code, Detail: msg})
		return fmt.Errorf("%w: status=%d code=%s", ErrFatalAuth, resp.StatusCode, code)
	}
	return fmt.Errorf("heartbeat failed: status=%d code=%s msg=%s", resp.StatusCode, code, msg)
}

func (c *Client) Run(ctx context.Context) error {
	// Initial heartbeat validates token and checker version before waiting.
	backoffIdx := 0
	for {
		err := c.SendHeartbeat(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrFatalAuth) || errors.Is(err, ErrVersionRejected) {
			return err
		}
		delay := c.backoffDelay(&backoffIdx)
		c.emit(ClientEvent{Kind: EventBackoff, Detail: err.Error(), Delay: delay})
		if err := sleepCtx(ctx, delay); err != nil {
			return err
		}
	}

	lastHB := time.Now()
	backoffIdx = 0

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(lastHB) >= c.cfg.HeartbeatInterval {
			if err := c.SendHeartbeat(ctx); err != nil {
				if errors.Is(err, ErrFatalAuth) || errors.Is(err, ErrVersionRejected) {
					return err
				}
			} else {
				lastHB = time.Now()
			}
		}

		status, apiResp, retryAfter, err := c.doWaitOnce(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			delay := c.backoffDelay(&backoffIdx)
			c.emit(ClientEvent{Kind: EventBackoff, Detail: err.Error(), Delay: delay})
			if err := sleepCtx(ctx, delay); err != nil {
				return err
			}
			continue
		}

		errCode := ""
		errMsg := ""
		if apiResp.Error != nil {
			errCode = apiResp.Error.Code
			errMsg = apiResp.Error.Message
		}

		switch status {
		case http.StatusOK:
			backoffIdx = 0
			dataBytes, _ := json.Marshal(apiResp.Data)
			var wd hub.WaitResponseData
			_ = json.Unmarshal(dataBytes, &wd)

			if wd.Shadow {
				c.emit(ClientEvent{Kind: EventShadowObserved, StatusCode: status, Detail: fmt.Sprintf("obs=%d", len(wd.ShadowObservations))})
			} else if !wd.WakeAgent || len(wd.Items) == 0 {
				c.emit(ClientEvent{Kind: EventTimeout, StatusCode: status})
			} else {
				for _, item := range wd.Items {
					if !c.markLeaseSeen(item) {
						it := item
						c.emit(ClientEvent{Kind: EventWakeDeduplicated, StatusCode: status, Item: &it})
						continue
					}
					it := item
					c.emit(ClientEvent{Kind: EventWake, StatusCode: status, Item: &it})
					if c.cfg.WakeHandler != nil {
						_ = c.cfg.WakeHandler(ctx, item)
					}
				}
			}
			jitter := c.randomJitter(c.cfg.ReconnectJitterMax)
			if err := sleepCtx(ctx, jitter); err != nil {
				return err
			}

		case http.StatusUnauthorized, http.StatusForbidden:
			if errCode == hub.ErrCheckerVersion {
				c.emit(ClientEvent{Kind: EventVersionRejected, StatusCode: status, Code: errCode, Detail: errMsg})
				return fmt.Errorf("%w: %s (%s)", ErrVersionRejected, errCode, errMsg)
			}
			c.emit(ClientEvent{Kind: EventFatalAuth, StatusCode: status, Code: errCode, Detail: errMsg})
			return fmt.Errorf("%w: status=%d code=%s", ErrFatalAuth, status, errCode)

		case http.StatusConflict:
			if errCode == hub.ErrWaitReplaced {
				c.emit(ClientEvent{Kind: EventWaitReplaced, StatusCode: status, Code: errCode, Detail: errMsg})
				if c.cfg.StopOnReplaced {
					return fmt.Errorf("%w: %s", ErrWaitReplaced, errMsg)
				}
				delay := c.backoffDelay(&backoffIdx)
				if err := sleepCtx(ctx, delay); err != nil {
					return err
				}
				continue
			}
			if errCode == hub.ErrModePoll {
				c.emit(ClientEvent{Kind: EventModePoll, StatusCode: status, Code: errCode, Detail: errMsg})
				if c.cfg.StopOnModePoll {
					return fmt.Errorf("%w: %s", ErrModePoll, errMsg)
				}
				delay := c.backoffDelay(&backoffIdx)
				if err := sleepCtx(ctx, delay); err != nil {
					return err
				}
				continue
			}
			delay := c.backoffDelay(&backoffIdx)
			c.emit(ClientEvent{Kind: EventBackoff, StatusCode: status, Code: errCode, Delay: delay})
			if err := sleepCtx(ctx, delay); err != nil {
				return err
			}

		case http.StatusLocked:
			c.emit(ClientEvent{Kind: EventPaused, StatusCode: status, Code: errCode, Detail: errMsg})
			delay := c.backoffDelay(&backoffIdx)
			if err := sleepCtx(ctx, delay); err != nil {
				return err
			}

		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			delay := retryAfter
			if delay <= 0 {
				delay = c.backoffDelay(&backoffIdx)
			} else {
				delay += c.randomJitter(c.cfg.ReconnectJitterMax / 2)
			}
			c.emit(ClientEvent{Kind: EventRetryAfter, StatusCode: status, Code: errCode, Delay: delay})
			if err := sleepCtx(ctx, delay); err != nil {
				return err
			}

		default:
			delay := c.backoffDelay(&backoffIdx)
			c.emit(ClientEvent{Kind: EventBackoff, StatusCode: status, Code: errCode, Delay: delay})
			if err := sleepCtx(ctx, delay); err != nil {
				return err
			}
		}
	}
}

func (c *Client) backoffDelay(idx *int) time.Duration {
	step := c.cfg.BackoffSteps[*idx]
	if *idx < len(c.cfg.BackoffSteps)-1 {
		*idx++
	}
	return step + c.randomJitter(c.cfg.ReconnectJitterMax)
}

func (c *Client) doWaitOnce(ctx context.Context) (int, hub.APIResponse, time.Duration, error) {
	u, err := url.Parse(strings.TrimRight(c.cfg.HubURL, "/") + "/api/v2/hub/wait")
	if err != nil {
		return 0, hub.APIResponse{}, 0, err
	}
	q := u.Query()
	q.Set("timeout", c.cfg.WaitTimeout.String())
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, hub.APIResponse{}, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	req.Header.Set("X-Checker-Version", c.cfg.Version)
	if c.cfg.BinaryHash != "" {
		req.Header.Set("X-Checker-Hash", c.cfg.BinaryHash)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, hub.APIResponse{}, 0, err
	}
	defer resp.Body.Close()

	var retryAfter time.Duration
	if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil && secs > 0 {
			retryAfter = time.Duration(secs) * time.Second
		}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return resp.StatusCode, hub.APIResponse{}, retryAfter, err
	}
	var parsed hub.APIResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return resp.StatusCode, hub.APIResponse{}, retryAfter, fmt.Errorf("invalid hub json (status=%d): %w", resp.StatusCode, err)
	}
	return resp.StatusCode, parsed, retryAfter, nil
}
