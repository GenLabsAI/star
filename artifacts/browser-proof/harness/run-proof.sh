#!/usr/bin/env bash
# Reproduce the browser-tool proof recording.
#
#   STAR_CORE=/path/to/star-core ./run-proof.sh
#
# Needs: node, python3, the agent-browser CLI with Chrome installed, and
# asciinema + agg on PATH for the recording. The browser bridge itself only
# needs agent-browser; the rest is the proof harness.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../../.." && pwd)"
WORK="${WORK:-/tmp/star-proof}"
APP_PORT="${APP_PORT:-8799}"
MODEL_PORT="${MODEL_PORT:-8899}"
# agg needs a font; point this at a directory holding a monospace TTF when the
# machine has no system fonts (a bare container, for example).
AGG_FONT_DIR="${AGG_FONT_DIR:-}"
STAR_CORE="${STAR_CORE:-$WORK/star-core}"

mkdir -p "$WORK/conf" "$WORK/data" "$WORK/work"
cd "$WORK/work"

cleanup() {
  [[ -n "${APP_PID:-}" ]] && kill "$APP_PID" 2>/dev/null || true
  [[ -n "${MODEL_PID:-}" ]] && kill "$MODEL_PID" 2>/dev/null || true
}
trap cleanup EXIT

# The app the browser drives, and the scripted model that asks for the steps.
PORT="$APP_PORT" node "$HERE/demo-app.mjs" >"$WORK/app.log" 2>&1 &
APP_PID=$!
python3 "$HERE/scripted-model.py" "$MODEL_PORT" "http://127.0.0.1:$APP_PORT/login" \
  >"$WORK/model.log" 2>&1 &
MODEL_PID=$!

for _ in $(seq 1 50); do
  curl -fsS -o /dev/null "http://127.0.0.1:$APP_PORT/login" && break
  sleep 0.2
done
curl -fsS -o /dev/null "http://127.0.0.1:$MODEL_PORT/v1/models"

# Star config: one custom OpenAI-compatible provider, and the browser tool
# pre-approved so the recording is not a sequence of permission dialogs.
python3 - "$WORK/conf/crush.json" "$MODEL_PORT" "$WORK" <<'PY'
import json, sys
path, model_port, work = sys.argv[1], sys.argv[2], sys.argv[3]
cfg = {
    "providers": {
        "scripted": {
            "name": "Scripted (proof harness)",
            "type": "openai",
            "base_url": f"http://127.0.0.1:{model_port}/v1",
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

python3 "$HERE/record.py" "$WORK/proof.cast" "$STAR_CORE"

if command -v agg >/dev/null 2>&1; then
  agg_args=(--speed 2 --font-size 16 --idle-time-limit 2)
  if [[ -n "$AGG_FONT_DIR" ]]; then
    agg_args+=(--font-dir "$AGG_FONT_DIR" --font-family "DejaVu Sans Mono")
  fi
  agg "${agg_args[@]}" "$WORK/proof.cast" "$WORK/browser-proof.gif"
  echo "gif: $WORK/browser-proof.gif"
fi
