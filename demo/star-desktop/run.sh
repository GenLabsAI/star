#!/usr/bin/env bash
# Run Paseo's web client against a Star-scoped daemon.
#
# Paseo serves the web UI from the daemon's own HTTP server, so the browser,
# the API and the WebSocket share one origin and nothing needs a bridge.
#
# Usage:
#   ./run.sh                      # web UI on http://localhost:6767/
#   PORT=7000 ./run.sh            # another port
#   PASEO_LISTEN=0.0.0.0:6767 ./run.sh   # reachable from other devices
#
# Requirements: `paseo` on PATH (`npm install -g @getpaseo/cli`) and a Star
# binary (`star` on PATH, or `STAR_BIN=/path/to/star`; it does not have to
# be on PATH).
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
export PASEO_HOME="${PASEO_HOME:-$HERE/.paseo}"
PORT="${PORT:-6767}"
LISTEN="${PASEO_LISTEN:-127.0.0.1:$PORT}"

STAR="$(command -v "${STAR_BIN:-star}" 2>/dev/null || true)"
if [[ -z "$STAR" ]]; then
  echo "error: no Star binary: install the Star CLI or set STAR_BIN" >&2
  exit 1
fi
if ! command -v paseo >/dev/null 2>&1; then
  echo "error: paseo is not on PATH; npm install -g @getpaseo/cli" >&2
  exit 1
fi

# 1. Register Star as an ACP provider, the same entry the desktop app reads.
# Paseo spawns this binary from its config, so name it by its absolute path:
# the demo does not need Star on PATH.
export STAR_LAUNCHER_PATH="$STAR"
"$STAR" paseo

# 2. Serve the web UI, and listen where the browser can reach the daemon.
paseo daemon config set features.webUi.enabled true >/dev/null
paseo daemon config set daemon.listen "$LISTEN" >/dev/null

echo "Paseo web UI: http://localhost:$PORT/"
echo "Star provider: $("$STAR" paseo --check 2>&1)"
if [[ "$LISTEN" != 127.0.0.1:* ]]; then
  echo "Anyone who can reach $LISTEN can use this daemon; set a password with"
  echo "  paseo daemon set-password"
fi

# 3. Foreground daemon; its log already names the listening address.
exec paseo daemon run
