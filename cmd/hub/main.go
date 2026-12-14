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
	"strings"
	"syscall"
	"time"

	"agentops-v2-spike/internal/hub"
)

func main() {
	var (
		listenAddr        = flag.String("listen", "127.0.0.1:8080", "HTTP listen address")
		dataDir           = flag.String("data-dir", "", "Directory for persistent hub state and audit log")
		minCheckerVersion = flag.String("min-checker-version", "2.1.0", "Minimum allowed checker semver")
		maxGlobalConns    = flag.Int("max-global-conns", 48, "Maximum concurrent wait+SSE connections")
		maxConnsPerIP     = flag.Int("max-conns-per-ip", 24, "Maximum concurrent connections per IP")
		trustProxy        = flag.Bool("trust-proxy", false, "Trust X-Forwarded-For from reverse proxy")
		pilotInit         = flag.Bool("pilot-init", true, "Initialize 4 core pilot agents in poll mode if missing")
	)
	flag.Parse()

	cfg := hub.DefaultConfig()
	cfg.DataDir = *dataDir
	cfg.MinCheckerVersion = *minCheckerVersion
	cfg.MaxGlobalConns = *maxGlobalConns
	cfg.MaxConnsPerIP = *maxConnsPerIP
	cfg.TrustProxyHeaders = *trustProxy

	if pepper := strings.TrimSpace(os.Getenv("AGENTOPS_HUB_PEPPER")); pepper != "" {
		cfg.TokenPepper = []byte(pepper)
	}
	if salt := strings.TrimSpace(os.Getenv("AGENTOPS_HUB_IP_SALT")); salt != "" {
		cfg.RemoteAddrSalt = []byte(salt)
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
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	fmt.Printf("agentops hub v2.1 listening on %s (min_checker_version=%s)\n", *listenAddr, cfg.MinCheckerVersion)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("hub server failed: %v", err)
	}
}
