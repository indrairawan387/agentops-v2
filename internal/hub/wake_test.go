package hub

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWakeState_CountCursorAntiLoopKillSwitch(t *testing.T) {
	_, srv := setupPilotHub(t, TestConfig(t.TempDir()))
	client := &http.Client{Timeout: 5 * time.Second}
	// Captain message mentioning grey creates a pending delivery.
	resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send",
		postMessageReq{ThreadID: "thr_captain", Kind: "chat_captain", Body: "halo @grey rahasia-isi", Mentions: []string{"grey"}},
		map[string]string{"Idempotency-Key": "wake-1"})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("captain send status=%d body=%s", resp.StatusCode, raw)
	}
	// Other agent checker forbidden.
	resp, _ = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/agents/grey/wake-state", "tok-chk-arlo", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("other checker wake-state = %d want 403", resp.StatusCode)
	}
	resp, raw = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/agents/grey/wake-state", "tok-chk-grey", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("wake-state status=%d body=%s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "rahasia-isi") {
		t.Fatalf("wake-state leaked body: %s", raw)
	}
	var env struct {
		Data struct {
			PendingCount int      `json:"pending_count"`
			Cursor       string   `json:"cursor"`
			Changed      bool     `json:"changed"`
			Kinds        []string `json:"kinds"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.PendingCount != 1 || !env.Data.Changed || env.Data.Cursor == "" {
		t.Fatalf("wake-state = %+v", env.Data)
	}
	// Same cursor -> unchanged.
	_, raw = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/agents/grey/wake-state?cursor="+env.Data.Cursor, "tok-chk-grey", nil, nil)
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Changed {
		t.Fatalf("same cursor reported changed")
	}
	// Kill switch: pause grey -> pending reported 0.
	resp, raw = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/agents/grey/pause", "tok-admin", pauseReq{Paused: true, Reason: "test"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pause status=%d body=%s", resp.StatusCode, raw)
	}
	_, raw = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/agents/grey/wake-state", "tok-chk-grey", nil, nil)
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.PendingCount != 0 {
		t.Fatalf("paused pending = %d want 0", env.Data.PendingCount)
	}
}
