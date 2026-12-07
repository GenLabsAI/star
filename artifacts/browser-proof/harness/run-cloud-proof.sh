#!/usr/bin/env bash
# Reproduce the cloud/ACP browser proof recording.
#
#   STAR_CORE=/path/to/star-core ./run-cloud-proof.sh
#
# Needs: go (to build nothing here), node, python3 with aiohttp and websockets,
# the agent-browser CLI with Chrome installed, and agg on PATH for the GIF.
# The turn never calls a model: the ACP agent on the other end of the relay is
# scripted, so no LLM credential is involved.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../../.." && pwd)"
WORK="${WORK:-/tmp/star-cloud-proof}"
APP_PORT="${APP_PORT:-8799}"
CLOUD_PORT="${CLOUD_PORT:-8944}"
STAR_CORE="${STAR_CORE:-$WORK/star-core}"
PYTHON="${PYTHON:-python3}"
AGG_FONT_DIR="${AGG_FONT_DIR:-}"
# The mock checks this key on the session-create call, and Star sends it as
# the user token. Exported before the mock starts, or the mock keeps its
# default and every turn is refused with 401.
export MOCK_USER_KEY="${MOCK_USER_KEY:-proof-harness}"
# Everything the agent spawned by the mock needs is exported before the mock
# starts, since a child only inherits what its parent already has.
export ACP_PROOF_LOG="$WORK/evidence"
export ACP_DEMO_URL="http://127.0.0.1:$APP_PORT/login"
export ACP_BROWSER_SESSION="star-cloud-proof"

mkdir -p "$WORK/conf" "$WORK/data" "$WORK/work" "$WORK/evidence"
cd "$WORK/work"

cleanup() {
  [[ -n "${APP_PID:-}" ]] && kill "$APP_PID" 2>/dev/null || true
  [[ -n "${CLOUD_PID:-}" ]] && kill "$CLOUD_PID" 2>/dev/null || true
}
trap cleanup EXIT

PORT="$APP_PORT" node "$HERE/demo-app.mjs" >"$WORK/app.log" 2>&1 &
APP_PID=$!
"$PYTHON" "$HERE/mock-cloud.py" "$CLOUD_PORT" >"$WORK/cloud.log" 2>&1 &
CLOUD_PID=$!

for _ in $(seq 1 50); do
  curl -fsS -o /dev/null "http://127.0.0.1:$APP_PORT/login" && break
  sleep 0.2
done
for _ in $(seq 1 50); do
  grep -q "listening" "$WORK/cloud.log" 2>/dev/null && break
  sleep 0.2
done

# Star config: one provider so the model picker has a model, metrics off, and
# an isolated data directory. Cloud mode never calls this model -- the ACP
# agent on the other side is scripted -- but a cloud turn still needs a
# selected model to travel in the session config.
"$PYTHON" - "$WORK/conf/crush.json" "$CLOUD_PORT" "$WORK" <<'PY'
import json, sys
path, cloud_port, work = sys.argv[1], sys.argv[2], sys.argv[3]
cfg = {
    "providers": {
        "scripted": {
            "name": "Scripted (proof harness)",
            "type": "openai",
            "base_url": f"http://127.0.0.1:{cloud_port}/v1",
            "api_key": "proof-harness",
            "models": [{
                "id": "scripted",
                "name": "Scripted model",
                "context_window": 200000,
                "default_max_tokens": 4096,
            }],
        }
    },
    "models": {
        "large": {"provider": "scripted", "model": "scripted"},
        "small": {"provider": "scripted", "model": "scripted"},
    },
    "permissions": {"allowed_tools": ["browser", "view", "ls", "glob", "grep"]},
    "options": {
        "disable_default_providers": True,
        "disable_metrics": True,
        "disable_provider_auto_update": True,
        "data_directory": work + "/data",
    },
}
json.dump(cfg, open(path, "w"), indent=2)
PY

export CRUSH_GLOBAL_CONFIG="$WORK/conf"
export CRUSH_GLOBAL_DATA="$WORK/data"
# Cloud mode reads these; the mock only checks the user key, and the agent
# never calls a model. A dummy git token keeps the token prompt out of the
# recording.
export DECA_API_KEY="$MOCK_USER_KEY"
export DECA_AGENT_API_BASE_URL="http://127.0.0.1:$CLOUD_PORT"
export DECA_MODEL=scripted
export DECA_MODEL_BASE_URL="http://127.0.0.1:$CLOUD_PORT/v1"
export DECA_MODEL_API_KEY=proof-harness
export DECA_GIT_TOKEN=proof-harness

"$PYTHON" "$HERE/record-cloud.py" "$WORK/cloud-proof.cast" "$STAR_CORE"

# What the turn produced, read back from Star's own message store, plus what
# the ACP agent received over the wire.
"$PYTHON" "$HERE/dump-tool-calls.py" "$WORK/data/crush.db" | tee "$WORK/evidence/tool-calls.txt"

if command -v agg >/dev/null 2>&1; then
  agg_args=(--speed 2 --font-size 16 --idle-time-limit 2)
  if [[ -n "$AGG_FONT_DIR" ]]; then
    agg_args+=(--font-dir "$AGG_FONT_DIR" --font-family "DejaVu Sans Mono")
  fi
  agg "${agg_args[@]}" "$WORK/cloud-proof.cast" "$WORK/cloud-browser-proof.gif"
  echo "gif: $WORK/cloud-browser-proof.gif"
fi
