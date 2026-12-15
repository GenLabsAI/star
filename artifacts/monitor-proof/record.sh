#!/usr/bin/env bash
# Record one stage of the monitor proof (issue #45) in colour.
#
# The model is a scripted local OpenAI-compatible endpoint (stub_model.py):
# this machine has no provider credentials. Star itself is the real binary
# built from the worktree (after runs) or the base commit (before runs), so the
# effective tool list, the monitor tool, the background shell, the monitor
# line and the wake are production code.
#
#   record.sh line      # the monitor status line right after the watch starts
#   record.sh question  # a question typed and answered while it runs
#   record.sh wake      # the command ends while Star is busy answering the
#                       # question; the agent must wake on its own with the
#                       # result
#
# Each run writes <out>/<tag><stage>.cast (the colour recording) and the
# stills named in frames-<tag><stage>.json. A cast without SGR colour is
# refused.
set -euo pipefail

stage="${1:?usage: record.sh line|question|wake}"
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
run="$repo/.proofwork/monitor-$stage"
home="$run/home"
workspace="$run/workspace"
port="${PORT:-8979}"
tools="$repo/.prooftools"
tag="${STAR_PROOF_TAG:-}"
outdir="${STAR_PROOF_OUT:-$here/out}"
frames_json="${STAR_PROOF_FRAMES:-$here/frames-$stage.json}"
star_bin="${STAR_PROOF_BIN:-$repo/bin/star}"

export PATH="$repo/.toolchain/go/bin:/tmp/goroot/bin:$PATH"
export CGO_ENABLED=0 GOEXPERIMENT=greenteagc
export PROOF_FONTS="$tools/fonts"
# The agent runs the test inside the TUI. Point it at the warm caches so the
# turn does not auto-background at the one-minute mark.
export GOCACHE="${GOCACHE:-$(go env GOCACHE)}"
export GOPATH="${GOPATH:-$(go env GOPATH)}"
export GOMODCACHE="${GOMODCACHE:-$(go env GOMODCACHE)}"

chmod -R u+w "$run" 2>/dev/null || true
rm -rf "$run"
mkdir -p "$home" "$workspace" "$outdir"

cat > "$workspace/crush.json" <<JSON
{
  "options": {
    "disable_default_providers": true,
    "disable_provider_auto_update": true,
    "disable_notifications": true
  },
  "permissions": {"allowed_tools": ["bash", "monitor", "job_kill", "view", "grep", "glob"]},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": "http://127.0.0.1:$port/v1", "api_key": "test",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 200000, "default_max_tokens": 4096}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}
JSON

git -C "$workspace" init -q
GIT_AUTHOR_NAME=Proof GIT_AUTHOR_EMAIL=proof@example.invalid \
  GIT_COMMITTER_NAME=Proof GIT_COMMITTER_EMAIL=proof@example.invalid \
  git -C "$workspace" commit -q --allow-empty -m "fixture workspace"

if [ ! -x "$star_bin" ]; then
  (cd "$repo" && go build -o "$star_bin" ./main.go)
fi

answer_delay=0
if [ "$stage" = "wake" ]; then
  answer_delay="${STAR_PROOF_ANSWER_DELAY:-4}"
fi

STAR_PROOF_REPO="$repo" STAR_PROOF_MARKER=monitor45devserver \
  STAR_PROOF_ANSWER_DELAY="$answer_delay" \
  python3 "$here/stub_model.py" "$port" "$here/stub-requests-$tag$stage.jsonl" &
stub=$!
trap 'kill $stub 2>/dev/null || true' EXIT
sleep 1

PROOF_HOME="$home" PROOF_PATH="$PATH" \
  "$tools/bin/python" "$here/cast.py" \
  "$star_bin" "$workspace" "$outdir/$tag$stage.cast" "$stage" "$repo"

"$tools/bin/python" "$here/render_cast.py" \
  "$outdir/$tag$stage.cast" "$frames_json" "$outdir"

echo "done: $tag$stage"
