#!/usr/bin/env bash
# Runs INSIDE a cloud environment (an orb), not on the local machine.
#
# It stands in for the harness image work that ships later: start the
# real reference edge (internal/preview/edge) and the real publisher
# (internal/preview/publisher) inside the machine, give them a public
# front door through an outbound tunnel, and then get out of the way.
# No demo server is started here: the *agent* starts the app, and the
# publisher notices the listener on its own, exactly as it will when it
# ships in the image.
#
# Required env:
#   SESSION_ID  the Star chat session id the previews belong to
#   EDGE_TOKEN  bearer token for the edge's control routes
# Optional env:
#   ROOT        directory the publisher watches (default /tmp/e2e-app)
#   STAR_BRANCH (default feat/cloud-previews)
#   EDGE_PORT   (default 18099, loopback only)
#   WORK        (default /tmp/e2e)
set -euo pipefail

SESSION_ID="${SESSION_ID:?SESSION_ID is required}"
EDGE_TOKEN="${EDGE_TOKEN:?EDGE_TOKEN is required}"
ROOT="${ROOT:-/tmp/e2e-app}"
STAR_BRANCH="${STAR_BRANCH:-feat/cloud-previews}"
EDGE_PORT="${EDGE_PORT:-18099}"
WORK="${WORK:-/tmp/e2e}"

mkdir -p "$ROOT" "$WORK/logs"
echo "machine: $(hostname) $(uname -sr)"

if ! command -v go >/dev/null 2>&1; then
  echo "go: installing a toolchain into $WORK/go"
  curl -fsSL -o "$WORK/go.tgz" https://go.dev/dl/go1.23.5.linux-amd64.tar.gz
  mkdir -p "$WORK/go"
  tar -C "$WORK/go" -xzf "$WORK/go.tgz" --strip-components=1
  export PATH="$WORK/go/bin:$PATH"
fi
echo "go: $(go version)"

if [ ! -d "$WORK/star/.git" ]; then
  git clone --depth 1 --branch "$STAR_BRANCH" \
    https://github.com/GenLabsAI/star.git "$WORK/star"
fi
(cd "$WORK/star" && go build -o "$WORK/previewedge" ./tools/previewedge)
echo "previewedge: built"

if [ ! -x "$WORK/cloudflared" ]; then
  curl -fsSL -o "$WORK/cloudflared" \
    https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-amd64
  chmod +x "$WORK/cloudflared"
fi
# The machine has no inbound address, so the public front door is an
# outbound-only tunnel. It dies with the environment, which is one of
# the independent ends of a preview's teardown.
setsid nohup "$WORK/cloudflared" tunnel --url "http://127.0.0.1:$EDGE_PORT" \
  --no-autoupdate --logfile "$WORK/logs/cloudflared.log" \
  > "$WORK/logs/cloudflared.out" 2>&1 &
PUBLIC=""
for _ in $(seq 1 60); do
  PUBLIC=$(grep -ohE 'https://[a-z0-9-]+\.trycloudflare\.com' \
    "$WORK/logs/cloudflared.log" "$WORK/logs/cloudflared.out" 2>/dev/null | head -1 || true)
  [ -n "$PUBLIC" ] && break
  sleep 1
done
if [ -z "$PUBLIC" ]; then
  echo "tunnel: failed; log follows"
  tail -20 "$WORK/logs/cloudflared.log" || true
  exit 1
fi
echo "tunnel: $PUBLIC"

setsid nohup "$WORK/previewedge" \
  -listen "127.0.0.1:$EDGE_PORT" \
  -public "$PUBLIC" \
  -token "$EDGE_TOKEN" \
  -root "$ROOT" \
  -session "$SESSION_ID" \
  -interval 300ms \
  > "$WORK/logs/previewedge.log" 2>&1 &

CODE="000"
for _ in $(seq 1 40); do
  CODE=$(curl -s -o /dev/null -m 5 -w '%{http_code}' "$PUBLIC/" || true)
  [ "$CODE" != "000" ] && break
  sleep 1
done
echo "edge: answering through the tunnel (http $CODE)"
echo "root: $ROOT (watching for listeners; none published yet)"
echo "EDGE=$PUBLIC"
