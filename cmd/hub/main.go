package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agentops-v2-spike/internal/hub"
)

func main() {
	var (
		listenAddr        = flag.String("listen", "127.0.0.1:8080", "HTTP listen address")
		dataDir           = flag.String("data-dir", "", "Directory for persistent hub state and audit log (env AGENTOPS_HUB_DATA_DIR)")
		stateFile         = flag.String("state-file", "", "Explicit state file path (default <data-dir>/state.json, env AGENTOPS_HUB_STATE_FILE)")
		fileRoot          = flag.String("file-root", "", "Read-only project file root; empty disables the file index (env AGENTOPS_HUB_FILE_ROOT)")
		minCheckerVersion = flag.String("min-checker-version", "2.1.0", "Minimum allowed checker semver")
		maxGlobalConns    = flag.Int("max-global-conns", 48, "Maximum concurrent wait+SSE connections")
		maxConnsPerIP     = flag.Int("max-conns-per-ip", 24, "Maximum concurrent connections per IP")
		trustProxy        = flag.Bool("trust-proxy", false, "Trust X-Forwarded-For from reverse proxy")
		pilotInit         = flag.Bool("pilot-init", true, "Initialize 4 core pilot agents in poll mode if missing")
		maxBodyBytes      = flag.Int("max-body-bytes", 4<<20, "Maximum request body size for write endpoints (env AGENTOPS_HUB_MAX_BODY_BYTES)")
		loginRatePerMin   = flag.Int("login-rate-per-min", 20, "Login/bootstrap attempts per IP per minute (env AGENTOPS_HUB_LOGIN_RATE_PER_MIN)")
	)
	flag.Parse()

	cfg := hub.DefaultConfig()
	cfg.DataDir = *dataDir
	if cfg.DataDir == "" {
		cfg.DataDir = strings.TrimSpace(os.Getenv("AGENTOPS_HUB_DATA_DIR"))
	}
	cfg.StateFile = *stateFile
	if cfg.StateFile == "" {
		cfg.StateFile = strings.TrimSpace(os.Getenv("AGENTOPS_HUB_STATE_FILE"))
	}
	cfg.FileRoot = *fileRoot
	if cfg.FileRoot == "" {
		cfg.FileRoot = strings.TrimSpace(os.Getenv("AGENTOPS_HUB_FILE_ROOT"))
	}
	cfg.MinCheckerVersion = *minCheckerVersion
	cfg.MaxGlobalConns = *maxGlobalConns
	cfg.MaxConnsPerIP = *maxConnsPerIP
	cfg.TrustProxyHeaders = *trustProxy
	cfg.MaxRequestBodyBytes = *maxBodyBytes
	cfg.LoginRateLimitPerMin = *loginRatePerMin

	if v := strings.TrimSpace(os.Getenv("AGENTOPS_HUB_MAX_BODY_BYTES")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.MaxRequestBodyBytes = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("AGENTOPS_HUB_LOGIN_RATE_PER_MIN")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.LoginRateLimitPerMin = n
		}
	}

	// Bootstrap/TOTP secrets are deployment inputs, never compiled-in defaults.
	cfg.BootstrapCode = strings.TrimSpace(os.Getenv("AGENTOPS_WEB_BOOTSTRAP_CODE"))
	if secret := strings.TrimSpace(os.Getenv("AGENTOPS_WEB_TOTP_SECRET")); secret != "" {
		cfg.TOTPSecret = []byte(secret)
	}
	if cfg.BootstrapCode == "" {
		log.Printf("bootstrap code not configured; a random one-time code will be generated (persisted to <data-dir>/bootstrap_code.txt when data-dir is set)")
	}
	if len(cfg.TOTPSecret) == 0 {
		log.Printf("WARNING: AGENTOPS_WEB_TOTP_SECRET is empty; TOTP login is disabled (passkey remains)")
	}

	if pepper := strings.TrimSpace(os.Getenv("AGENTOPS_HUB_PEPPER")); pepper != "" {
		cfg.TokenPepper = []byte(pepper)
	}
	if salt := strings.TrimSpace(os.Getenv("AGENTOPS_HUB_IP_SALT")); salt != "" {
		cfg.RemoteAddrSalt = []byte(salt)
	}
	if cfg.DataDir == "" && cfg.StateFile == "" {
		log.Printf("WARNING: persistent state disabled (set -data-dir or AGENTOPS_HUB_DATA_DIR); drafts/approvals/calendar will not survive restart")
	}

	h, err := hub.NewHub(cfg)
	if err != nil {
		log.Fatalf("init hub: %v", err)
	}
	if *pilotInit {
		h.RegisterPilot4Agents(hub.ModePoll)
	}
	if adminTok := strings.TrimSpace(os.Getenv("AGENTOPS_HUB_ADMIN_TOKEN")); adminTok != "" {
		h.RegisterToken(adminTok, hub.ScopeAdmin, "admin")
	}
	if tok := strings.TrimSpace(os.Getenv("AGENTOPS_HUB_PIXEL_CHECKER_TOKEN")); tok != "" {
		h.RegisterToken(tok, hub.ScopeHubWait, "pixel")
	}
	if tok := strings.TrimSpace(os.Getenv("AGENTOPS_HUB_PIXEL_AGENT_TOKEN")); tok != "" {
		h.RegisterToken(tok, hub.ScopeAgent, "pixel")
	}
	if tok := strings.TrimSpace(os.Getenv("AGENTOPS_HUB_CAMISADO_AGENT_TOKEN")); tok != "" {
		h.RegisterToken(tok, hub.ScopeAgent, "camisado")
	}

	for _, a := range []string{"grey", "arlo", "camisado"} {
		env := "AGENTOPS_HUB_" + strings.ToUpper(a) + "_CHECKER_TOKEN"
		if tok := strings.TrimSpace(os.Getenv(env)); tok != "" {
			h.RegisterToken(tok, hub.ScopeHubWait, a)
		}
	}
	for _, a := range []string{"grey", "arlo"} {
		env := "AGENTOPS_HUB_" + strings.ToUpper(a) + "_AGENT_TOKEN"
		if tok := strings.TrimSpace(os.Getenv(env)); tok != "" {
			h.RegisterToken(tok, hub.ScopeAgent, a)
		}
	}
	srv := &http.Server{
		Addr:              *listenAddr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// WriteTimeout must stay 0: it is an absolute deadline for the whole
		// response, which would kill long-lived SSE streams after 45s. Slow
		// clients are bounded by IdleTimeout/heartbeats and the connection caps.
		WriteTimeout:   0,
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	fmt.Printf("agentops hub v2.6 readiness listening on %s (min_checker_version=%s)\n", *listenAddr, cfg.MinCheckerVersion)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("hub server failed: %v", err)
	}
}
