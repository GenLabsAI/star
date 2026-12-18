#!/usr/bin/env bash
# Record the 256 KiB cut proof from the real Star binary.
#
# The model is the scripted local OpenAI-compatible endpoint in
# stub_model.py: this machine has no provider credentials. The account is the
# stand-in threads API in serve.py, named by DECA_AGENT_API_BASE_URL.
# Everything between them -- the agent loop, the message store, the thread
# recorder, the 256 KiB cut and the TUI -- is production code built from
# this worktree.
#
# Output: frames/long-answer.cast, its stills, and the account side under
# .proofwork/thread-cap/account: events.jsonl (every event exactly as Star
# sent it) and shortened-event.json (the cut event, for the report).
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
run="$repo/.proofwork/thread-cap"
port_threads="${PORT_THREADS:-8841}"
port_model="${PORT_MODEL:-8979}"
python="$repo/.prooftools/pyenv/bin/python"

export PATH="${PROOF_GO:-/tmp/go/bin}:$PATH"
export GOCACHE="${GOCACHE:-$repo/.gocache}"
export GOPATH="${GOPATH:-$repo/.gopath}"
export TMPDIR="${TMPDIR:-$repo/.gotmp}"
export CGO_ENABLED=0 GOEXPERIMENT=greenteagc GOFLAGS=-mod=mod

mkdir -p "$GOCACHE" "$GOPATH" "$TMPDIR"

rm -rf "$run"
mkdir -p "$run" "$run/account" "$here/frames"
rm -f "$here"/frames/*.cast "$here"/frames/*.raw "$here"/frames/*.png
rm -f "$here"/stub-requests.jsonl

# The fixture workspace: one file to read, a git remote so the session has a
# real project key, and a mock provider pointed at stub_model.py.
ws="$run/ws"
mkdir -p "$ws/internal/api"
cat > "$ws/internal/api/handlers.go" <<'GO'
package api

// LoginHandler serves POST /login.
func LoginHandler(userID string, password string) error {
	return checkPassword(userID, password)
}
GO
cat > "$ws/crush.json" <<JSON
{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "permissions": {"allowed_tools": ["bash", "view", "grep", "glob"]},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": "http://127.0.0.1:$port_model/v1", "api_key": "test",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 400000, "default_max_tokens": 4096}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}
JSON
git -C "$ws" init -q
git -C "$ws" remote add origin https://github.com/genlabsai/thread-cap-proof.git
git -C "$ws" add -A
GIT_AUTHOR_NAME=Proof GIT_AUTHOR_EMAIL=proof@example.invalid \
  GIT_COMMITTER_NAME=Proof GIT_COMMITTER_EMAIL=proof@example.invalid \
  git -C "$ws" commit -q -m "fixture workspace"

mkdir -p "$run/home"

(cd "$repo" && go build -o bin/star ./main.go)

"$python" "$here/serve.py" "$port_threads" "$run/account" &
serve=$!
"$python" "$here/stub_model.py" "$port_model" "$here/stub-requests.jsonl" &
stub=$!
trap 'kill $serve $stub 2>/dev/null || true' EXIT
sleep 1

PROOF_PATH="$PATH" \
PROOF_THREADS_URL="http://127.0.0.1:$port_threads" \
  "$python" "$here/cast.py" "$repo/bin/star" "$run/home" "$ws" \
  "$here/frames/long-answer.cast"

"$python" "$here/render_cast.py" "$here/frames/long-answer.cast" "$here/frames" --scan

echo
echo "== account side =="
cat "$run/account/api-report.json"
echo
echo "the cut event is in $run/account/shortened-event.json"
