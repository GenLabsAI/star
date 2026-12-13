#!/usr/bin/env bash
# Record the fork proof from the real Star binary.
#
# The model is the scripted local OpenAI-compatible endpoint in
# stub_model.py: this machine has no provider credentials. Everything
# above the model -- the fork command, the message copy, the session list,
# the TUI -- is production code built from this worktree.
#
# One recording, five stills:
#   01  the original conversation, approach A
#   02  the fork, same turns, title "Fork of Checkout retries"
#   03  the fork gives approach B
#   04  both conversations in the session list
#   05  the original still works and still answers on approach A
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
run="${PROOF_RUN:-/tmp/fork-proof-run}"
port="${PORT:-8981}"
python="${PROOF_PYTHON:-python3}"

export PATH="$(dirname "${GO_BIN:-/tmp/go/bin/go}"):$PATH"
export GOCACHE="${GOCACHE:-/tmp/gocache}"
export GOPATH="${GOPATH:-/tmp/gopath}"
export CGO_ENABLED=0 GOFLAGS=-mod=mod

rm -rf "$run"
mkdir -p "$run" "$here/frames"
rm -f "$here"/frames/*.cast "$here"/frames/*.raw "$here"/frames/*.png
rm -f "$here/stub-requests.jsonl"

make_workspace() {
  local ws="$1"
  mkdir -p "$ws/internal/api" "$ws/internal/auth"
  cat > "$ws/internal/api/handlers.go" <<'GO'
package api

// LoginHandler serves POST /login. The handler only parses the request and
// hands it to the session package.
func LoginHandler(userID string, password string) error {
	return checkPassword(userID, password)
}
GO
  cat > "$ws/crush.json" <<JSON
{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "permissions": {"allowed_tools": ["bash", "view", "grep", "glob"]},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": "http://127.0.0.1:$port/v1", "api_key": "test",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 200000, "default_max_tokens": 4096}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}
JSON
  git -C "$ws" init -q
  git -C "$ws" add -A
  GIT_AUTHOR_NAME=Proof GIT_AUTHOR_EMAIL=proof@example.invalid \
    GIT_COMMITTER_NAME=Proof GIT_COMMITTER_EMAIL=proof@example.invalid \
    git -C "$ws" commit -q -m "fixture workspace"
}

make_workspace "$run/ws"
make_workspace "$run/ws-cloud"
make_workspace "$run/ws-acp"
mkdir -p "$run/home" "$run/home-cloud" "$run/home-acp"

go build -o "$repo/bin/star" ./main.go

"$python" "$here/stub_model.py" "$port" "$here/stub-requests.jsonl" &
stub=$!
trap 'kill $stub 2>/dev/null || true' EXIT
sleep 1

PROOF_PATH="$PATH" "$python" "$here/cast.py" \
  "$repo/bin/star" "$run/home" "$run/ws" "$here/frames/fork.cast" fork

PROOF_PATH="$PATH" "$python" "$here/cast.py" \
  "$repo/bin/star" "$run/home-cloud" "$run/ws-cloud" \
  "$here/frames/cloud.cast" cloud

PROOF_FONTS="$repo/.prooftools/fonts" "$python" "$here/render_cast.py" \
  "$here/frames/fork.cast" "$here/frames" --scan --set fork
PROOF_FONTS="$repo/.prooftools/fonts" "$python" "$here/render_cast.py" \
  "$here/frames/cloud.cast" "$here/frames" --scan --set cloud

# The desktop's call and `star run --fork`, both against the real binary.
PATH="$PATH" HOME="$run/home-acp" TERM=dumb \
  CRUSH_GLOBAL_CONFIG="$run/home-acp/.config/crush" \
  CRUSH_GLOBAL_DATA="$run/home-acp/.local/share/crush" \
  "$python" "$here/acp_fork.py" "$repo/bin/star" "$run/ws-acp" \
  "$here/acp-fork.json"

echo "done"
