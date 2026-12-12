#!/usr/bin/env bash
# Record issue 64's queue proof from the real Star binary.
#
# The model is the scripted local OpenAI-compatible endpoint in
# stub_model.py: this machine has no provider credentials. Everything
# above the model -- the agent loop, the message queue, the queue list,
# the removal and edit paths and the TUI -- is production code built from
# this worktree.
#
# One recording: a turn runs while three messages are queued with
# alt+enter, the expanded queue list is opened, one row is removed, the
# next is moved back into the editor, and the message left in the queue
# runs once the turn ends.
#
# Output: frames/queue-edit.cast, its stills, and stub-requests.jsonl (one
# line per model request, so the recording can be audited).
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
run="$repo/.proofwork/queue"
port="${PORT:-8979}"
python="$repo/.prooftools/pyenv/bin/python"

export PATH="$repo/.prooftools/go/bin:$PATH"
export GOCACHE="${GOCACHE:-$repo/.gocache}"
export GOPATH="${GOPATH:-$repo/.gopath}"
export TMPDIR="${TMPDIR:-$repo/.gotmp}"
export CGO_ENABLED=0 GOEXPERIMENT=greenteagc GOFLAGS=-mod=mod

rm -rf "$run"
mkdir -p "$run" "$here/frames"
rm -f "$here"/frames/*.cast "$here"/frames/*.raw "$here"/frames/*.png "$here"/frames/*.txt
rm -f "$here/stub-requests.jsonl"

# The fixture the cloud of tools may touch: the API handler the agent
# starts with. Nothing here is imported by the proof; it exists so a real
# `grep` call has something true to read.
make_workspace() {
  local ws="$1"
  mkdir -p "$ws/internal/api"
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
mkdir -p "$run/home"

if [ ! -x "$repo/bin/star" ]; then
  (cd "$repo" && go build -o bin/star ./main.go)
fi

"$python" "$here/stub_model.py" "$port" "$here/stub-requests.jsonl" &
stub=$!
trap 'kill $stub 2>/dev/null || true' EXIT
sleep 1

PROOF_PATH="$PATH" "$python" "$here/cast.py" \
  "$repo/bin/star" "$run/home" "$run/ws" \
  "$here/frames/queue-edit.cast" queue-edit

"$python" "$here/render_cast.py" "$here/frames/queue-edit.cast" "$here/frames" --scan --set queue-edit

echo "done"
