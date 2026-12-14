package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func setupSSEReplayTestHub(t *testing.T) (*Hub, *httptest.Server) {
	t.Helper()
	cfg := TestConfig(t.TempDir())
	h, err := NewHub(cfg)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	h.RegisterPool12Agents(ModeWait)
	h.registerWebHandlers()

	// Register tokens for gateway read/admin
	h.RegisterToken("tok-gw-read", ScopeGatewayRead, "gw_session_1")
	h.RegisterToken("tok-admin", ScopeAdmin, "admin_laptop")

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return h, srv
}

func TestSSE_Replay_WithCookieSession(t *testing.T) {
	_, srv := setupSSEReplayTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	_, sessID := loginWebSession(t, client, srv.URL, false)

	// 1. Connect SSE WITHOUT last_event_id first, get initial :connected
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()

	req1, _ := http.NewRequestWithContext(ctx1, http.MethodGet, srv.URL+"/api/v2/web/events/stream", nil)
	req1.Header.Set("Accept", "text/event-stream")
	req1.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: sessID})
	resp1, err := client.Do(req1)
	if err != nil {
		t.Fatalf("first sse connect failed: %v", err)
	}
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("first sse status = %d, want 200", resp1.StatusCode)
	}

	// Read initial : connected comment
	reader1 := bufio.NewReader(resp1.Body)
	line, err := reader1.ReadString('\n')
	if err != nil {
		t.Fatalf("read initial line: %v", err)
	}
	t.Logf("SSE1 connected: %q", line)
	if !strings.HasPrefix(line, ": connected") {
		t.Errorf("expected ': connected', got %q", line)
	}

	// Small delay before sending message
	time.Sleep(100 * time.Millisecond)

	// 2. Send a captain message (creates message.created event)
	reqBody := captainSendReq{
		Body:     "halo @arlo x",
		Mentions: []string{"arlo"},
	}
	respSend, rawSend := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/captain/send", "", reqBody, map[string]string{
		"Cookie":          "agentops_v2_session=" + sessID,
		"X-AgentOps-CSRF": "1",
	})
	if respSend.StatusCode != http.StatusOK {
		t.Fatalf("captain send failed: %d (%s)", respSend.StatusCode, string(rawSend))
	}

	var sendResult struct {
		OK       bool   `json:"ok"`
		ThreadID string `json:"thread_id"`
	}
	if err := json.Unmarshal(rawSend, &sendResult); err != nil {
		t.Fatalf("unmarshal send response: %v", err)
	}
	if !sendResult.OK || sendResult.ThreadID == "" {
		t.Fatalf("unexpected send result: %+v", sendResult)
	}
	threadID := sendResult.ThreadID

	// 3. Wait for message.created event on first SSE connection
	var gotEvent bool
	var lastEventIDSeen int64
	for i := 0; i < 30; i++ {
		line, err := reader1.ReadString('\n')
		if err != nil {
			t.Logf("SSE1 read error at i=%d: %v", i, err)
			break
		}
		t.Logf("SSE1 line: %q", line)
		if strings.HasPrefix(line, "id: ") {
			if id, err := parseInt(strings.TrimSpace(line[4:])); err == nil {
				lastEventIDSeen = id
				t.Logf("SSE1 lastEventIDSeen: %d", lastEventIDSeen)
			}
		}
		if strings.HasPrefix(line, "event: message.created") {
			dataLine, _ := reader1.ReadString('\n')
			t.Logf("SSE1 data: %q", dataLine)
			if strings.HasPrefix(dataLine, "data: ") {
				var ev Event
				if err := json.Unmarshal([]byte(strings.TrimSpace(dataLine[6:])), &ev); err == nil {
					t.Logf("SSE1 parsed ev: %+v", ev)
					if ev.Type == "message.created" && ev.ThreadID == threadID {
						gotEvent = true
						break
					}
				}
			}
		}
	}
	if !gotEvent {
		t.Fatalf("did not receive message.created event on first SSE connection")
	}
	if lastEventIDSeen == 0 {
		t.Fatalf("expected to see event ID")
	}

	cancel1()
	time.Sleep(50 * time.Millisecond)

	// 4. Connect SECOND SSE with last_event_id BEFORE the message (lastEventIDSeen - 1)
	// Should replay the message.created event exactly once
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()

	lastBefore := lastEventIDSeen - 1
	if lastBefore < 0 {
		lastBefore = 0
	}
	replayBeforeURL := srv.URL + "/api/v2/web/events/stream" + "?last_event_id=" + strconv.FormatInt(lastBefore, 10)
	req2, _ := http.NewRequestWithContext(ctx2, http.MethodGet, replayBeforeURL, nil)
	req2.Header.Set("Accept", "text/event-stream")
	req2.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: sessID})
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("second sse connect failed: %v", err)
	}
	defer resp2.Body.Close()

	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("second sse status = %d, want 200 (url=%s)", resp2.StatusCode, replayBeforeURL)
	}

	reader2 := bufio.NewReader(resp2.Body)
	replayCount := 0
	for i := 0; i < 15; i++ {
		line, err := reader2.ReadString('\n')
		if err != nil {
			break
		}
		t.Logf("SSE2 line: %q", line)
		if strings.HasPrefix(line, "event: message.created") {
			dataLine, _ := reader2.ReadString('\n')
			t.Logf("SSE2 data: %q", dataLine)
			if strings.HasPrefix(dataLine, "data: ") {
				var ev Event
				if err := json.Unmarshal([]byte(strings.TrimSpace(dataLine[6:])), &ev); err == nil {
					if ev.Type == "message.created" && ev.ThreadID == threadID {
						replayCount++
					}
				}
			}
		}
	}
	if replayCount != 1 {
		t.Errorf("expected exactly 1 replay of message.created with last_event_id before, got %d", replayCount)
	}

	cancel2()
	time.Sleep(50 * time.Millisecond)

	// 5. Connect THIRD SSE with last_event_id AFTER the message (lastEventIDSeen)
	// Should NOT replay the message.created event (no duplicate)
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()

	replayAfterURL := srv.URL + "/api/v2/web/events/stream?last_event_id=" + strconv.FormatInt(lastEventIDSeen, 10)
	req3, _ := http.NewRequestWithContext(ctx3, http.MethodGet, replayAfterURL, nil)
	req3.Header.Set("Accept", "text/event-stream")
	req3.AddCookie(&http.Cookie{Name: "agentops_v2_session", Value: sessID})
	resp3, err := client.Do(req3)
	if err != nil {
		t.Fatalf("third sse connect failed: %v", err)
	}
	defer resp3.Body.Close()

	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("third sse status = %d, want 200", resp3.StatusCode)
	}

	reader3 := bufio.NewReader(resp3.Body)
	replayCountAfter := 0
	for i := 0; i < 10; i++ {
		line, err := reader3.ReadString('\n')
		if err != nil {
			break
		}
		if strings.HasPrefix(line, "event: message.created") {
			dataLine, _ := reader3.ReadString('\n')
			if strings.HasPrefix(dataLine, "data: ") {
				var ev Event
				if err := json.Unmarshal([]byte(strings.TrimSpace(dataLine[6:])), &ev); err == nil {
					if ev.Type == "message.created" && ev.ThreadID == threadID {
						replayCountAfter++
					}
				}
			}
		}
	}
	if replayCountAfter != 0 {
		t.Errorf("expected 0 replay of message.created with last_event_id after, got %d", replayCountAfter)
	}
}

func parseInt(s string) (int64, error) {
	return strconv.ParseInt(s, 10, 64)
}
