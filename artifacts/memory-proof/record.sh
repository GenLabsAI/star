#!/usr/bin/env bash
# Drive the real star TUI through the memory proof and record it in colour.
#
# The model is a scripted local OpenAI-compatible endpoint (see
# stub_model.py) because this machine has no provider credentials. Star
# itself is the real binary built from this worktree: its agent loop, the
# memory tool and credential guard, the knowledge store, the prompt
# injection, the post-turn extractor and the TUI are production code.
#
# Star runs in a 170x45 pty with TERM=xterm-256color, COLORTERM=truecolor
# and CLICOLOR_FORCE=1, and every byte it writes is recorded to an
# asciinema cast. render_cast.py refuses a cast with no SGR colour.
#
# Output: frames/memory.cast (the colour recording), frames/*.png (stills),
# stub-requests.jsonl, and a copy of the knowledge directory.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
run="$repo/.proofwork/run"
home="$run/home"
workspace="$run/workspace"
port="${PORT:-8977}"

export PATH="$repo/.prooftools/go/bin:$PATH"
export GOCACHE="${GOCACHE:-$repo/.gocache}"
export GOPATH="${GOPATH:-$repo/.gopath}"
export TMPDIR="${TMPDIR:-$repo/.gotmp}"
export CGO_ENABLED=0 GOEXPERIMENT=greenteagc GOFLAGS=-mod=mod

rm -rf "$run"
mkdir -p "$home" "$workspace" "$here/frames"
rm -f "$here"/frames/*.png "$here"/frames/*.cast "$here"/frames/*.txt
rm -rf "$here/knowledge"

cat > "$workspace/crush.json" <<JSON
{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "permissions": {"allowed_tools": ["bash", "memory", "view", "grep", "glob"]},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": "http://127.0.0.1:$port/v1", "api_key": "test",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 200000, "default_max_tokens": 4096}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}
JSON

# A repo of its own: memory's repo scope resolves against the git root,
# and the fixture must not write into this worktree's .crush directory.
git -C "$workspace" init -q
GIT_AUTHOR_NAME=Proof GIT_AUTHOR_EMAIL=proof@example.invalid \
  GIT_COMMITTER_NAME=Proof GIT_COMMITTER_EMAIL=proof@example.invalid \
  git -C "$workspace" commit -q --allow-empty -m "fixture workspace"

export PROOF_STAR="$repo/bin/star"
if [ ! -x "$repo/bin/star" ]; then
  (cd "$repo" && go build -o bin/star ./main.go)
fi

STAR_PROOF_REPO="$repo" python3 "$here/stub_model.py" "$port" "$here/stub-requests.jsonl" &
stub=$!
trap 'kill $stub 2>/dev/null || true' EXIT
sleep 1

PROOF_HOME="$home" PROOF_PATH="$PATH" \
  "$repo/.prooftools/bin/python" "$here/cast.py" \
  "$repo/bin/star" "$workspace" "$here/frames/memory.cast" "$repo"

cp -r "$workspace/.crush/knowledge" "$here/knowledge" 2>/dev/null || true

"$repo/.prooftools/bin/python" "$here/render_cast.py" \
  "$here/frames/memory.cast" "$here/frames" --scan

echo "done"
