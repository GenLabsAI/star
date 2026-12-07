#!/usr/bin/env bash
# Runs INSIDE a cloud environment (an orb), not on the local machine.
#
# It does what the harness will do once the publisher ships in the image:
# start the listener the agent asked for, build the real presenter
# (tools/previewedge) from the feature branch, put a public tunnel in
# front of the edge, and let the publisher notice the listener and mint
# a URL. Nothing here invents a second implementation: the edge and the
# publisher are the same packages internal/preview/edge and
# internal/preview/publisher that tools/previewedge wires together.
#
# Required env:
#   SESSION_ID  the Star chat session id the previews belong to
#   EDGE_TOKEN  bearer token for the edge's control routes
# Optional env:
#   STAR_BRANCH (default feat/cloud-previews)
#   EDGE_PORT   (default 18099, loopback only)
#   APP_PORT    (default 18411, the listener the "agent" started)
#   WORK        (default /tmp/preview-proof)
set -euo pipefail

SESSION_ID="${SESSION_ID:?SESSION_ID is required}"
EDGE_TOKEN="${EDGE_TOKEN:?EDGE_TOKEN is required}"
STAR_BRANCH="${STAR_BRANCH:-feat/cloud-previews}"
EDGE_PORT="${EDGE_PORT:-18099}"
APP_PORT="${APP_PORT:-18411}"
WORK="${WORK:-/tmp/preview-proof}"

mkdir -p "$WORK/site" "$WORK/logs"

# ── 1. The app the agent "just started" ──────────────────────────────
HOSTNAME_SHORT=$(hostname)
cat > "$WORK/site/index.html" <<HTML
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Cloud preview</title>
<style>
  body{margin:0;min-height:100vh;display:grid;place-items:center;
       background:#0b0d12;color:#e7e9ee;
       font:16px/1.6 ui-sans-serif,system-ui,-apple-system,sans-serif}
  main{max-width:34rem;padding:2rem}
  h1{margin:0 0 .5rem;font-size:1.6rem;letter-spacing:-.02em}
  p{margin:.4rem 0;color:#9aa1b1}
  code{background:#171b23;border:1px solid #242a36;border-radius:.35rem;
       padding:.15rem .4rem;color:#c9d1e0}
  .dot{display:inline-block;width:.6rem;height:.6rem;border-radius:50%;
       background:#3ddc84;margin-right:.5rem;vertical-align:middle}
</style>
</head>
<body>
<main>
  <h1><span class="dot"></span>Served from a cloud machine</h1>
  <p>This page is a process inside an ephemeral environment, proxied
     through the preview edge by a capability URL.</p>
  <p>host <code>$HOSTNAME_SHORT</code></p>
  <p>port <code>$APP_PORT</code></p>
  <p>served at <code>$(date -u +%Y-%m-%dT%H:%M:%SZ)</code></p>
</main>
</body>
</html>
HTML

# setsid puts each long-lived process in its own session, so a tool call
# that times out and is killed as a process group does not take the
# preview down with it.
(cd "$WORK/site" && setsid nohup python3 -m http.server "$APP_PORT" \
  > "$WORK/logs/app.log" 2>&1 &)
echo "listener: python3 -m http.server $APP_PORT in $WORK/site"

# ── 2. The real edge + publisher, built from the branch ──────────────
if ! command -v go >/dev/null 2>&1; then
  echo "go: not on PATH, installing a toolchain into $WORK/go"
  curl -fsSL -o "$WORK/go.tgz" https://go.dev/dl/go1.23.5.linux-amd64.tar.gz
  mkdir -p "$WORK/go"
  tar -C "$WORK/go" -xzf "$WORK/go.tgz" --strip-components=1
  export PATH="$WORK/go/bin:$PATH"
fi
echo "go: $(go version)"

REPO_DIR="$WORK/star"
if [ ! -d "$REPO_DIR/.git" ]; then
  git clone --depth 1 --branch "$STAR_BRANCH" \
    "https://github.com/GenLabsAI/star.git" "$REPO_DIR"
fi
(cd "$REPO_DIR" && go build -o "$WORK/previewedge" ./tools/previewedge)
echo "previewedge: built $WORK/previewedge"

# ── 3. A public tunnel to the edge ───────────────────────────────────
# The environment has no inbound address, so the public front door is an
# outbound-only tunnel. It dies with this process, which is one of the
# independent ends of the preview's teardown.
if [ ! -x "$WORK/cloudflared" ]; then
  curl -fsSL -o "$WORK/cloudflared" \
    https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-amd64
  chmod +x "$WORK/cloudflared"
fi
setsid nohup "$WORK/cloudflared" tunnel --url "http://127.0.0.1:$EDGE_PORT" \
  --no-autoupdate --logfile "$WORK/logs/cloudflared.log" \
  > "$WORK/logs/cloudflared.out" 2>&1 &
PUBLIC=""
for _ in $(seq 1 45); do
  PUBLIC=$(grep -ohE 'https://[a-z0-9-]+\.trycloudflare\.com' \
    "$WORK/logs/cloudflared.log" "$WORK/logs/cloudflared.out" 2>/dev/null | head -1 || true)
  [ -n "$PUBLIC" ] && break
  sleep 1
done
if [ -z "$PUBLIC" ]; then
  echo "tunnel: no public URL yet; tail follows"
  tail -20 "$WORK/logs/cloudflared.log" || true
  exit 1
fi
echo "tunnel: $PUBLIC"

# ── 4. Edge + publisher ──────────────────────────────────────────────
setsid nohup "$WORK/previewedge" \
  -listen "127.0.0.1:$EDGE_PORT" \
  -public "$PUBLIC" \
  -token "$EDGE_TOKEN" \
  -root "$WORK/site" \
  -session "$SESSION_ID" \
  > "$WORK/logs/previewedge.log" 2>&1 &
for _ in $(seq 1 25); do
  grep -q 'PREVIEW port=' "$WORK/logs/previewedge.log" 2>/dev/null && break
  sleep 1
done
echo "TUNNEL=$PUBLIC"
if grep -q 'PREVIEW port=' "$WORK/logs/previewedge.log"; then
  grep 'PREVIEW port=' "$WORK/logs/previewedge.log"
else
  echo "no preview minted yet; log follows"
  cat "$WORK/logs/previewedge.log"
  exit 1
fi
