#!/usr/bin/env bash
# Reproduce the image-block proof frames.
#
#   STAR_CORE=/path/to/star-core ./run-proof.sh
#
# Needs: python3 with pyte and pillow, and a built star core. The model is
# scripted; the terminal, the tool call and the frames are real.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
WORK="${WORK:-/tmp/ccocks-img/proof}"
MODEL_PORT="${MODEL_PORT:-8899}"
STAR_CORE="${STAR_CORE:-/tmp/ccocks-img/star-core}"

mkdir -p "$WORK/conf" "$WORK/data" "$WORK/work/screenshots" "$WORK/out"
cd "$WORK/work"

cleanup() {
  [[ -n "${MODEL_PID:-}" ]] && kill "$MODEL_PID" 2>/dev/null || true
}
trap cleanup EXIT

python3 "$HERE/make-screenshot.py" screenshots/tall-screenshot.png
python3 "$HERE/scripted-model.py" "$MODEL_PORT" "screenshots/tall-screenshot.png" \
  >"$WORK/model.log" 2>&1 &
MODEL_PID=$!

for _ in $(seq 1 50); do
  curl -fsS -o /dev/null "http://127.0.0.1:$MODEL_PORT/v1/models" && break
  sleep 0.2
done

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
                "capabilities": {"vision": True, "audio": False},
            }],
        }
    },
    "models": {
        "large": {"provider": "scripted", "model": "scripted"},
        "small": {"provider": "scripted", "model": "scripted"},
    },
    "permissions": {"allowed_tools": ["view", "ls", "glob", "grep"]},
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

STAR_CORE="$STAR_CORE" OUT="$WORK/out" python3 "$HERE/record.py"
echo "frames in $WORK/out"
