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

PYTHON="${PYTHON:-python3}"

mkdir -p "$WORK/conf" "$WORK/data" "$WORK/work/screenshots" "$WORK/out" "$WORK/bin"
cd "$WORK/work"

cleanup() {
  [[ -n "${MODEL_PID:-}" ]] && kill "$MODEL_PID" 2>/dev/null || true
}
trap cleanup EXIT

# A double click reaches the platform's file handler. Put a small
# xdg-open in front of PATH: it records the file the way a browser launch
# would, and, when Playwright is set up, opens that file in real Chromium and
# saves what the browser shows.
cat >"$WORK/bin/xdg-open" <<'SH'
#!/bin/sh
set -eu
file="${1:-}"
[ -n "$file" ] || exit 2
echo "$file" >>"${OPEN_LOG:-/tmp/star-opened.log}"
file "$file" >>"${OPEN_LOG:-/tmp/star-opened.log}" 2>&1 || true
if [ -n "${BROWSER_SHOT:-}" ] && [ -n "${PW_MODULE:-}" ] && [ -d "${PW_MODULE}" ]; then
  PLAYWRIGHT_BROWSERS_PATH="${PLAYWRIGHT_BROWSERS_PATH:-}" \
    node "${HERE:?}/open-in-browser.js" "$file" "$BROWSER_SHOT" \
    "${BROWSER_REPORT:-}" >>"${OPEN_LOG:-/tmp/star-opened.log}" 2>&1 &
fi
exit 0
SH
chmod +x "$WORK/bin/xdg-open"
export PATH="$WORK/bin:$PATH"
export HERE OPEN_LOG="$WORK/out/open.log"
export BROWSER_SHOT="$WORK/out/browser-shot.png"
export BROWSER_REPORT="$WORK/out/browser-report.json"
: >"$OPEN_LOG"

"$PYTHON" "$HERE/make-screenshot.py" screenshots/tall-screenshot.png
"$PYTHON" "$HERE/scripted-model.py" "$MODEL_PORT" "screenshots/tall-screenshot.png" \
  >"$WORK/model.log" 2>&1 &
MODEL_PID=$!

for _ in $(seq 1 50); do
  curl -fsS -o /dev/null "http://127.0.0.1:$MODEL_PORT/v1/models" && break
  sleep 0.2
done

"$PYTHON" - "$WORK/conf/crush.json" "$MODEL_PORT" "$WORK" <<'PY'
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

STAR_CORE="$STAR_CORE" OUT="$WORK/out" "$PYTHON" "$HERE/record.py"
echo "frames in $WORK/out"
