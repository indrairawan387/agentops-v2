#!/usr/bin/env bash
# Wake-state poll hook template (Fase A, poll 5 detik, ack cepat nol token). Params via env:
#   AGENTOPS_AGENT_ID, AGENTOPS_CHECKER_TOKEN_FILE (0600), AGENTOPS_HUB_URL
# Prints one ID-only wake line when cursor changes and pending > 0; silent otherwise.
# Kill switch: touch $STATE_DIR/wake-disabled  (or pause agent in hub).
set -u
AGENT="${AGENTOPS_AGENT_ID:-grey}"
HUB="${AGENTOPS_HUB_URL:-https://hub.alfva.my.id}"
TOKEN_FILE="${AGENTOPS_CHECKER_TOKEN_FILE:-$HOME/.config/agentops/v2-${AGENT}-checker-token.txt}"
STATE_DIR="${AGENTOPS_WAKE_STATE_DIR:-$HOME/hooks/state}"
mkdir -p "$STATE_DIR"
[ -f "$STATE_DIR/wake-disabled" ] && exit 0
[ -r "$TOKEN_FILE" ] || exit 0
STATE="$STATE_DIR/agentops-v2-${AGENT}-wake.json"
CURSOR=""
[ -f "$STATE" ] && CURSOR=$(python3 -c "import json,sys;print(json.load(open(sys.argv[1])).get('cursor',''))" "$STATE" 2>/dev/null || true)
TOKEN=$(cat "$TOKEN_FILE")
RESP=$(curl -s -m 10 -H "Authorization: Bearer $TOKEN" "$HUB/api/v2/hub/agents/$AGENT/wake-state?cursor=$CURSOR") || exit 0
# Fast ack for any of the 12 agents: received immediately, zero model tokens.
# Template 12 agen hanya ack received: hook/checker dilarang ack replied —
# ack replied hanya oleh worker sesudah balasan terkirim (WAKE-WORKER-PROMPT).
AGENT_TOKEN_FILE="${AGENTOPS_AGENT_TOKEN_FILE:-$HOME/.config/agentops/v2-${AGENT}-agent-token.txt}"
if [ -r "$AGENT_TOKEN_FILE" ]; then
  for MID in $(python3 -c "import json,sys; d=json.loads(sys.argv[1]).get('data') or {}; print(' '.join(i['message_id'] for i in d.get('items') or []))" "$RESP" 2>/dev/null); do
    curl -s -m 5 -X POST -H "Authorization: Bearer $(cat "$AGENT_TOKEN_FILE")" -H 'Content-Type: application/json' -d '{"state":"received"}' "$HUB/api/v2/hub/messages/$MID/ack" >/dev/null 2>&1 || true
  done
fi
python3 - "$STATE" "$RESP" <<'PY'
import json,sys
state_path, raw = sys.argv[1], sys.argv[2]
try:
    d = json.loads(raw).get("data") or {}
except Exception:
    sys.exit(0)
cursor, pending, changed = d.get("cursor",""), d.get("pending_count",0), d.get("changed",False)
json.dump({"cursor":cursor,"pending_count":pending}, open(state_path,"w"))
if changed and pending:
    print(f"wake agent pending={pending} cursor={cursor} kinds={','.join(d.get('kinds') or [])}")
PY
