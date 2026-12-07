#!/usr/bin/env bash
# Drive the real star TUI through the memory proof and capture the screen.
#
# The model is a scripted local OpenAI-compatible endpoint (see
# stub_model.py) because this machine has no provider credentials. Star
# itself is the real binary built from this worktree: its agent loop, the
# memory tool, the knowledge store, the prompt injection, the post-turn
# extractor and the TUI are all production code.
#
# Output: frames/*.ansi and frames/*.txt, stub-requests.jsonl, and a copy
# of the knowledge directory, all under this directory.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
work="$(mktemp -d)"
home="$work/home"
workspace="$work/workspace"
port="${PORT:-8977}"

mkdir -p "$home" "$workspace" "$here/frames"
rm -f "$here"/frames/*.ansi "$here"/frames/*.txt "$here"/frames/*.png
rm -rf "$here/knowledge"

cat > "$workspace/crush.json" <<JSON
{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": "http://127.0.0.1:$port/v1", "api_key": "test",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 200000, "default_max_tokens": 4096}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}
JSON

if [ ! -x "$repo/bin/star" ]; then
  (cd "$repo" && PATH="$HOME/.local/go/bin:$PATH" go build -o bin/star ./main.go)
fi

python3 "$here/stub_model.py" "$port" "$here/stub-requests.jsonl" &
stub=$!
trap 'kill $stub 2>/dev/null || true; tmux kill-session -t memproof 2>/dev/null || true' EXIT
sleep 1

tmux kill-session -t memproof 2>/dev/null || true
tmux new-session -d -s memproof -x 112 -y 34 \
  "cd '$workspace' && HOME='$home' XDG_CONFIG_HOME='$home/.config' XDG_DATA_HOME='$home/.local/share' \
   CRUSH_GLOBAL_CONFIG='$home/.config/crush' CRUSH_GLOBAL_DATA='$home/.local/share/crush' \
   '$repo/bin/star'"

shot() {
  tmux capture-pane -e -p -t memproof > "$here/frames/$1.ansi"
  tmux capture-pane -p -t memproof > "$here/frames/$1.txt"
  echo "captured $1"
}

# The first-run "initialize this project?" prompt; declining leaves the
# landing screen.
sleep 9
tmux send-keys -t memproof Escape
sleep 2

# Session one: the user states a fact worth keeping, in their own words.
tmux send-keys -t memproof "Remember this for the repo: never run go test ./... here. One linker process per package, about 1GB each, and it freezes the box. Run one package at a time with -count=1."
sleep 1
shot 01-session-one-prompt
tmux send-keys -t memproof Enter
sleep 6
shot 02-memory-tool-called

# The TUI surface: a slash command, no new terminal subcommand.
tmux send-keys -t memproof "/"
sleep 1
tmux send-keys -t memproof "memory"
sleep 1.5
tmux send-keys -t memproof Enter
sleep 2
shot 03-memory-dialog
tmux send-keys -t memproof Enter
sleep 1.5
shot 04-memory-entry
tmux send-keys -t memproof Escape
sleep 1
tmux send-keys -t memproof Escape
sleep 1

# Session two: a new session with an empty transcript.
tmux send-keys -t memproof C-n
sleep 3
shot 05-new-session

tmux send-keys -t memproof "how should I run the tests here?"
sleep 1
shot 06-session-two-question
tmux send-keys -t memproof Enter
sleep 6
shot 07-recalled-from-memory

# Post-turn capture: a turn that ran three commands and finished, with no
# memory tool call, is extracted without the user asking.
tmux send-keys -t memproof "take a look around the workspace and tell me what you see"
sleep 1
tmux send-keys -t memproof Enter
sleep 8
shot 08-turn-that-will-be-captured
sleep 4
shot 09-extraction-finished

tmux send-keys -t memproof "/"
sleep 1
tmux send-keys -t memproof "memory"
sleep 1.5
tmux send-keys -t memproof Enter
sleep 2
shot 10-memory-after-turn
tmux send-keys -t memproof Escape

cp -r "$workspace/.crush/knowledge" "$here/knowledge" 2>/dev/null || true
tmux send-keys -t memproof C-c
sleep 1
echo "done"
