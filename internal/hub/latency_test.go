package hub

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestLatency_PerAgentAckReply(t *testing.T) {
	_, srv := setupPilotHub(t, TestConfig(t.TempDir()))
	client := &http.Client{Timeout: 5 * time.Second}
	resp, _ := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/latency", "tok-chk-grey", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("checker latency = %d want 403", resp.StatusCode)
	}
	_, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send",
		postMessageReq{ThreadID: "thr_captain", Kind: "chat_captain", Body: "halo @grey", Mentions: []string{"grey"}},
		map[string]string{"Idempotency-Key": "lat-1"})
	_ = raw
	_, raw = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/agents/grey/wake-state", "tok-chk-grey", nil, nil)
	var env struct {
		Data struct {
			Items []map[string]string `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Data.Items) != 1 {
		t.Fatalf("items err=%v raw=%s", err, raw)
	}
	msgID := env.Data.Items[0]["message_id"]
	doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages/"+msgID+"/ack", "tok-agt-grey", ackReq{State: "received"}, nil)
	doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages/"+msgID+"/ack", "tok-agt-grey", ackReq{State: "replied"}, nil)
	resp, raw = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/latency", "tok-admin", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("latency %d %s", resp.StatusCode, raw)
	}
	var lat struct {
		Data struct {
			Agents []struct {
				AgentID string `json:"agent_id"`
				Acked   int    `json:"acked"`
				Replied int    `json:"replied"`
			} `json:"agents"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &lat); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range lat.Data.Agents {
		if a.AgentID == "grey" && a.Acked == 1 && a.Replied == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("grey latency missing: %s", raw)
	}
}

func sendAndAckGrey(t *testing.T, client *http.Client, srvURL, key string) {
	t.Helper()
	doReq(t, client, http.MethodPost, srvURL+"/api/v2/hub/messages", "tok-gw-send",
		postMessageReq{ThreadID: "thr_captain", Kind: "chat_captain", Body: "halo @grey", Mentions: []string{"grey"}},
		map[string]string{"Idempotency-Key": key})
	_, raw := doReq(t, client, http.MethodGet, srvURL+"/api/v2/hub/agents/grey/wake-state", "tok-chk-grey", nil, nil)
	var env struct {
		Data struct {
			Items []map[string]string `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Data.Items) == 0 {
		t.Fatalf("wake items err=%v raw=%s", err, raw)
	}
	// wake-state returns oldest pending first; take the item for this send by
	// acking the last pending entry created by the caller sequence — caller
	// controls serial sends, so ack every pending item idempotently.
	for _, it := range env.Data.Items {
		doReq(t, client, http.MethodPost, srvURL+"/api/v2/hub/messages/"+it["message_id"]+"/ack", "tok-agt-grey", ackReq{State: "received"}, nil)
		doReq(t, client, http.MethodPost, srvURL+"/api/v2/hub/messages/"+it["message_id"]+"/ack", "tok-agt-grey", ackReq{State: "replied"}, nil)
	}
}

func latencyGrey(t *testing.T, client *http.Client, srvURL, since string) (map[string]struct {
	Deliveries int `json:"deliveries"`
	Acked      int `json:"acked"`
	Replied    int `json:"replied"`
}, string) {
	t.Helper()
	u := srvURL + "/api/v2/hub/latency"
	if since != "" {
		u += "?since=" + url.QueryEscape(since)
	}
	resp, raw := doReq(t, client, http.MethodGet, u, "tok-admin", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("latency %d %s", resp.StatusCode, raw)
	}
	var lat struct {
		Data struct {
			Agents []struct {
				AgentID    string `json:"agent_id"`
				Deliveries int    `json:"deliveries"`
				Acked      int    `json:"acked"`
				Replied    int    `json:"replied"`
			} `json:"agents"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &lat); err != nil {
		t.Fatal(err)
	}
	out := map[string]struct {
		Deliveries int `json:"deliveries"`
		Acked      int `json:"acked"`
		Replied    int `json:"replied"`
	}{}
	for _, a := range lat.Data.Agents {
		out[a.AgentID] = struct {
			Deliveries int `json:"deliveries"`
			Acked      int `json:"acked"`
			Replied    int `json:"replied"`
		}{Deliveries: a.Deliveries, Acked: a.Acked, Replied: a.Replied}
	}
	return out, string(raw)
}

func TestLatency_SinceFiltersHistorical(t *testing.T) {
	_, srv := setupPilotHub(t, TestConfig(t.TempDir()))
	client := &http.Client{Timeout: 5 * time.Second}

	// Historical (dirty) delivery before since.
	sendAndAckGrey(t, client, srv.URL, "lat-since-old")

	time.Sleep(10 * time.Millisecond)
	since := time.Now().UTC().Format(time.RFC3339Nano)
	// New delivery after since.
	time.Sleep(10 * time.Millisecond)
	sendAndAckGrey(t, client, srv.URL, "lat-since-new")

	all, rawAll := latencyGrey(t, client, srv.URL, "")
	if g := all["grey"]; g.Deliveries != 2 || g.Acked != 2 || g.Replied != 2 {
		t.Fatalf("all latency grey = %+v want 2/2/2: %s", g, rawAll)
	}
	filtered, rawFiltered := latencyGrey(t, client, srv.URL, since)
	if g := filtered["grey"]; g.Deliveries != 1 || g.Acked != 1 || g.Replied != 1 {
		t.Fatalf("since latency grey = %+v want 1/1/1 (historical excluded): %s", g, rawFiltered)
	}
	// since in the far future excludes everything.
	future := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	none, rawNone := latencyGrey(t, client, srv.URL, future)
	if g, ok := none["grey"]; ok && (g.Deliveries != 0 || g.Acked != 0 || g.Replied != 0) {
		t.Fatalf("future since grey = %+v want absent/zero: %s", g, rawNone)
	}
}

func TestLatency_SinceInvalid(t *testing.T) {
	_, srv := setupPilotHub(t, TestConfig(t.TempDir()))
	client := &http.Client{Timeout: 5 * time.Second}
	resp, raw := doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/latency?since=not-a-time", "tok-admin", nil, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid since = %d want 400: %s", resp.StatusCode, raw)
	}
	// Checker still forbidden even with valid since.
	valid := time.Now().UTC().Format(time.RFC3339)
	resp, _ = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/latency?since="+url.QueryEscape(valid), "tok-chk-grey", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("checker since latency = %d want 403", resp.StatusCode)
	}
	// Valid RFC3339 since (seconds precision) accepted.
	resp, raw = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/latency?since="+url.QueryEscape(valid), "tok-admin", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid since = %d want 200: %s", resp.StatusCode, raw)
	}
}
