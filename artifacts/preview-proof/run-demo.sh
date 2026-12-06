#!/usr/bin/env bash
# End-to-end preview demo, runnable on any Linux box:
#   app starts -> publisher mints a URL -> URL serves the app ->
#   app exits -> URL 404s -> environment disposed -> URL is gone.
#
# This runs the reference edge and the environment-side publisher
# locally. It is not a cloud machine; see README.md for exactly what that
# does and does not prove.
set -uo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
OUT="${1:-$HERE/captures}"
EDGE_PORT="${EDGE_PORT:-18099}"
APP_PORT="${APP_PORT:-18411}"
BASE="http://127.0.0.1:$EDGE_PORT"
LOG="$OUT/edge.log"
mkdir -p "$OUT"
: >"$LOG"

say() { printf '%s\n' "$*"; }
run() { printf '$ %s\n' "$*"; "$@"; }

cleanup() {
  [ -n "${APP_PID:-}" ] && kill "$APP_PID" 2>/dev/null
  [ -n "${EDGE_PID:-}" ] && kill "$EDGE_PID" 2>/dev/null
  wait 2>/dev/null
}
trap cleanup EXIT

say "# building the reference edge"
run go build -o "$OUT/previewedge" "$REPO/tools/previewedge" || exit 1
say ""

say "# the environment: a workspace, a session, and the edge it publishes to"
( cd "$REPO/artifacts/preview-proof/demo-app" && exec python3 server.py "$APP_PORT" ) &
APP_PID=$!
"$OUT/previewedge" \
  -root "$REPO/artifacts/preview-proof/demo-app" \
  -listen "127.0.0.1:$EDGE_PORT" \
  -public "$BASE" \
  -session demo-session \
  >>"$LOG" 2>&1 &
EDGE_PID=$!

URL=""
for _ in $(seq 1 60); do
  URL="$(grep -o 'url=http://127.0.0.1:'"$EDGE_PORT"'/p/[A-Za-z0-9_-]*/' "$LOG" | tail -1 | cut -d= -f2- || true)"
  [ -n "$URL" ] && break
  sleep 0.25
done
if [ -z "$URL" ]; then
  say "no preview appeared; edge log:"
  cat "$LOG"
  exit 1
fi

say "[app] listening on 127.0.0.1:$APP_PORT (started by the agent, no command run)"
say "[env] published port $APP_PORT with no agent action:"
say "      $URL"
say ""

say "# the URL serves the running app, over the edge, with no platform credential"
run curl -sS -o /dev/null -w 'HTTP %{http_code}\n' "$URL"
run curl -sS "$URL" -o "$OUT/served-app.html"
run curl -sS "$URL" | sed -n 's/.*<title>\(.*\)<\/title>.*/title: \1/p'
say ""

say "# the app exits (agent restarts it, process crashes, job ends)"
kill "$APP_PID" 2>/dev/null; wait "$APP_PID" 2>/dev/null
for _ in $(seq 1 40); do
  grep -q 'Preview revoked' "$LOG" && break
  sleep 0.25
done
run curl -sS -o /dev/null -w 'HTTP %{http_code}\n' "$URL"
say ""

say "# the environment is disposed: the edge goes away with it"
kill "$EDGE_PID" 2>/dev/null; wait "$EDGE_PID" 2>/dev/null
EDGE_PID=""
run curl -sS --max-time 2 -o /dev/null -w 'HTTP %{http_code} (connection refused is 000)\n' "$URL" || true
say ""

say "# edge log"
sed 's/^/  /' "$LOG"
