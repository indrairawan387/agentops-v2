package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"sync"
	"time"

	"agentops-v2-spike/internal/spikehub"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "spike-cli failed: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg := spikehub.DefaultConfig()
	h := spikehub.NewHub(cfg)

	agents := []struct {
		id, name, role string
	}{
		{"camisado", "Camisado", "Orkestrator"},
		{"pixel", "Pixel", "Planner"},
		{"grey", "Grey", "Builder"},
		{"arlo", "Arlo", "Verifier"},
		{"astra", "Astra", "Researcher"},
		{"lyra", "Lyra", "Infra"},
		{"arka", "Arka", "Data"},
		{"rasya", "R.A.S.Y.A", "UI/UX"},
		{"alva", "A.L.V.A", "Finance"},
		{"orion", "O.R.I.O.N", "Monitor"},
		{"raven", "R.A.V.E.N.", "Security"},
		{"zeta", "Zeta", "Sandbox"},
	}
	for _, a := range agents {
		h.AddAgent(a.id, a.name, a.role, spikehub.ModeWait)
		h.RegisterToken("spike-chk-"+a.id, spikehub.ScopeHubWait, a.id)
		h.RegisterToken("spike-agt-"+a.id, spikehub.ScopeAgent, a.id)
	}
	h.RegisterToken("spike-gw-read", spikehub.ScopeGatewayRead, "gw_spike")
	h.RegisterToken("spike-gw-send", spikehub.ScopeGatewayCaptainSend, "indra")
	h.RegisterToken("spike-admin", spikehub.ScopeAdmin, "admin")

	srv := httptest.NewServer(h)
	defer srv.Close()

	tr := &http.Transport{MaxIdleConns: 32, MaxIdleConnsPerHost: 32}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}

	// 1. 12 concurrent waits + SSE do not block healthz/send.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	for _, a := range agents {
		id := a.id
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=2s", nil)
			req.Header.Set("Authorization", "Bearer spike-chk-"+id)
			resp, err := client.Do(req)
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v2/web/events/stream", nil)
		req.Header.Set("Authorization", "Bearer spike-gw-read")
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if h.ActiveWaiterCount() == 12 && h.ActiveSSECount() == 1 {
			break
		}
		time.Sleep(500 * time.Microsecond)
	}

	t0 := time.Now()
	resp, err := client.Get(srv.URL + "/api/v2/hub/healthz")
	if err != nil {
		return err
	}
	resp.Body.Close()
	healthzDur := time.Since(t0)

	cancel()
	wg.Wait()
	fmt.Printf("[1] 12 waits + 1 SSE open -> healthz=%v (status=%d)\n", healthzDur, resp.StatusCode)

	// 2. Measure 60-sample detection latency.
	const samples = 60
	latencies := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		done := make(chan time.Time, 1)
		go func() {
			req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v2/hub/wait?timeout=5s", nil)
			req.Header.Set("Authorization", "Bearer spike-chk-pixel")
			r, err := client.Do(req)
			if err == nil {
				_, _ = io.Copy(io.Discard, r.Body)
				r.Body.Close()
			}
			done <- time.Now()
		}()
		for !h.HasActiveWaiter("pixel") {
			time.Sleep(100 * time.Microsecond)
		}
		payload, _ := json.Marshal(map[string]interface{}{
			"thread_id": "thr_spike",
			"kind":      "chat_captain",
			"body":      fmt.Sprintf("msg %d", i),
			"mentions":  []string{"pixel"},
		})
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/hub/messages", bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer spike-gw-send")
		req.Header.Set("Content-Type", "application/json")
		sendStart := time.Now()
		r, err := client.Do(req)
		if err != nil {
			return err
		}
		r.Body.Close()
		wokeAt := <-done
		latencies = append(latencies, wokeAt.Sub(sendStart))
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p50 := latencies[(samples*50)/100]
	p95 := latencies[(samples*95)/100]
	fmt.Printf("[4] Detection latency (%d samples): min=%v p50=%v p95=%v max=%v\n",
		samples, latencies[0], p50, p95, latencies[len(latencies)-1])

	return nil
}
