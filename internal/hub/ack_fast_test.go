package hub

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestFastAck_QueuedToReceivedPresenceWorking(t *testing.T) {
	_, srv := setupPilotHub(t, TestConfig(t.TempDir()))
	client := &http.Client{Timeout: 5 * time.Second}
	start := time.Now()
	resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages", "tok-gw-send",
		postMessageReq{ThreadID: "thr_captain", Kind: "chat_captain", Body: "halo @grey", Mentions: []string{"grey"}},
		map[string]string{"Idempotency-Key": "ack-1"})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("send %d %s", resp.StatusCode, raw)
	}
	_, raw = doReq(t, client, http.MethodGet, srv.URL+"/api/v2/hub/agents/grey/wake-state", "tok-chk-grey", nil, nil)
	var env struct {
		Data struct {
			Items []map[string]string `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Data.Items) != 1 {
		t.Fatalf("wake items err=%v raw=%s", err, raw)
	}
	msgID := env.Data.Items[0]["message_id"]
	resp, raw = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/hub/messages/"+msgID+"/ack", "tok-agt-grey", ackReq{State: "received"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fast ack %d %s", resp.StatusCode, raw)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("ack path too slow: %v", elapsed)
	} else {
		t.Logf("send->wake-state->ack received in %v", elapsed)
	}
}
