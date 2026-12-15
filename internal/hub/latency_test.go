package hub

import (
	"encoding/json"
	"net/http"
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
