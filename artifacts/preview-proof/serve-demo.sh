#!/usr/bin/env bash
# Keeps the demo stack up for browser capture: the app in its workspace
# and the preview edge watching it. Prints the preview URL to stdout and
# keeps running until killed.
set -uo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
OUT="$HERE/captures"
EDGE_PORT="${EDGE_PORT:-18099}"
APP_PORT="${APP_PORT:-18411}"
BASE="http://127.0.0.1:$EDGE_PORT"
LOG="$OUT/edge.log"
mkdir -p "$OUT"
: >"$LOG"

cleanup() {
  [ -n "${APP_PID:-}" ] && kill "$APP_PID" 2>/dev/null
  [ -n "${EDGE_PID:-}" ] && kill "$EDGE_PID" 2>/dev/null
  wait 2>/dev/null
}
trap cleanup EXIT

go build -o "$OUT/previewedge" "$REPO/tools/previewedge" || exit 1
( cd "$HERE/demo-app" && exec python3 server.py "$APP_PORT" ) >"$OUT/app.log" 2>&1 &
APP_PID=$!
"$OUT/previewedge" \
  -root "$HERE/demo-app" \
  -listen "0.0.0.0:$EDGE_PORT" \
  -public "${PUBLIC_BASE:-$BASE}" \
  -session demo-session \
  >>"$LOG" 2>&1 &
EDGE_PID=$!

for _ in $(seq 1 80); do
  URL="$(grep -o 'url=[^ ]*/p/[A-Za-z0-9_-]*/' "$LOG" | tail -1 | cut -d= -f2- || true)"
  [ -n "$URL" ] && break
  sleep 0.25
done
printf '%s\n' "${URL:-}" >"$OUT/url.txt"
printf 'preview URL: %s\n' "${URL:-none}"
printf 'app pid: %s edge pid: %s\n' "$APP_PID" "$EDGE_PID"
wait "$EDGE_PID"
