package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"agentops-v2-spike/internal/checker"
	"agentops-v2-spike/internal/hub"
)

func main() {
	var (
		showVersion   = flag.Bool("version", false, "Print embedded checker semver and exit")
		verifyOnly    = flag.Bool("verify-only", false, "Verify binary SHA-256 and signed manifest, then exit")
		hubURL        = flag.String("hub-url", "", "Hub base URL (e.g. https://hub.alfva.my.id)")
		agentID       = flag.String("agent-id", "", "Target agent ID for this checker")
		tokenFile     = flag.String("token-file", "", "Path to 0600 checker token secret file")
		manifestPath  = flag.String("manifest", "", "Path to signed manifest JSON")
		releasePubKey = flag.String("release-pubkey", os.Getenv("AGENTOPS_CHECKER_RELEASE_PUBKEY"), "Ed25519 release public key (hex/base64; not stored in repo)")
		wakeCmd       = flag.String("wake-cmd", "", "Optional command invoked on wake with ID-only env vars")
		waitTimeout   = flag.Duration("wait-timeout", checker.DefaultConfig().WaitTimeout, "Long-poll wait timeout (default 25s)")
	)
	flag.Parse()

	if *showVersion {
		fmt.Println(checker.Version)
		return
	}

	if _, err := checker.ValidateSemver(checker.Version); err != nil {
		log.Fatalf("invalid embedded semver %q: %v", checker.Version, err)
	}

	exePath, err := os.Executable()
	if err != nil {
		log.Fatalf("resolve executable path: %v", err)
	}

	var verifiedHash string
	if *manifestPath != "" || *verifyOnly {
		if *manifestPath == "" {
			log.Fatal("--manifest is required for startup verification")
		}
		pubKey, err := checker.DecodePublicKey(*releasePubKey)
		if err != nil {
			log.Fatalf("invalid release public key: %v", err)
		}
		man, err := checker.VerifyBinaryAndManifest(exePath, *manifestPath, checker.Version, pubKey)
		if err != nil {
			log.Fatalf("startup manifest verification failed: %v", err)
		}
		verifiedHash = man.SHA256
		if *verifyOnly {
			fmt.Printf("verified version=%s sha256=%s\n", man.Version, man.SHA256)
			return
		}
	} else {
		sum, err := checker.ComputeFileSHA256(exePath)
		if err == nil {
			verifiedHash = sum
		}
	}

	var token string
	if *tokenFile != "" {
		token, err = checker.LoadTokenFile(*tokenFile)
		if err != nil {
			log.Fatalf("load token file: %v", err)
		}
	} else {
		token = strings.TrimSpace(os.Getenv("AGENTOPS_CHECKER_TOKEN"))
	}
	if token == "" {
		log.Fatal("checker token required via --token-file (0600) or AGENTOPS_CHECKER_TOKEN")
	}

	cfg := checker.DefaultConfig()
	cfg.HubURL = *hubURL
	cfg.AgentID = *agentID
	cfg.Token = token
	cfg.Version = checker.Version
	cfg.BinaryHash = verifiedHash
	cfg.WaitTimeout = *waitTimeout
	cfg.WakeHandler = func(ctx context.Context, item hub.WaitItem) error {
		if *wakeCmd == "" {
			return nil
		}
		// Strictly pass IDs only — never message body or tokens.
		cmd := exec.CommandContext(ctx, *wakeCmd)
		cmd.Env = append(os.Environ(),
			"AGENTOPS_AGENT_ID="+*agentID,
			"AGENTOPS_DELIVERY_ID="+item.DeliveryID,
			"AGENTOPS_MESSAGE_ID="+item.MessageID,
			"AGENTOPS_THREAD_ID="+item.ThreadID,
			"AGENTOPS_KIND="+item.Kind,
			"AGENTOPS_LEASE_EXPIRES_AT="+item.LeaseExpiresAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
		)
		return cmd.Run()
	}

	cli, err := checker.NewClient(cfg)
	if err != nil {
		log.Fatalf("init checker client: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := cli.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("checker exited: %v", err)
	}
}
