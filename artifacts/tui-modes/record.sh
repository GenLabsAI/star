#!/usr/bin/env bash
# Drive the real built Star binary in a terminal and capture how each mode
# changes the agent's behaviour.
#
# The model is the scripted local OpenAI-compatible endpoint in stub_model.py:
# this machine has no provider credentials. Everything above the model -- the
# agent loop, tools, permission modes, autopilot, and TUI -- is production code
# built from this worktree into bin/star-core.
#
# Each scenario gets a fresh workspace and HOME so no mode leaks into another.
# Captures are plain text (tmux capture-pane), plus the model request log for
# tool lists, system prompt, and autopilot requests.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
root="${TMPDIR:-/tmp}/star-tui-modes-proof"
port="${PORT:-8992}"
binary="${STAR_BINARY:-$repo/bin/star-core}"

rm -rf "$root"
mkdir -p "$root" "$here/captures"
rm -f "$here"/captures/*.txt "$here"/captures/*.jsonl

if [ ! -x "$binary" ]; then
  echo "missing binary: $binary (build with: go build -o bin/star-core .)" >&2
  exit 1
fi

SESSION="starproof"
STUB_SESSION="stubproof"
tmux kill-session -t "$SESSION" 2>/dev/null || true
tmux kill-session -t "$STUB_SESSION" 2>/dev/null || true
cleanup() {
  tmux kill-session -t "$SESSION" 2>/dev/null || true
  tmux kill-session -t "$STUB_SESSION" 2>/dev/null || true
}
trap cleanup EXIT

start_stub() {
  local log="$1"
  tmux kill-session -t "$STUB_SESSION" 2>/dev/null || true
  tmux new-session -d -s "$STUB_SESSION" "python3 '$here/stub_model.py' '$port' '$log'"
  for _ in $(seq 1 50); do
    if curl -sf "http://127.0.0.1:$port/v1/models" >/dev/null; then return 0; fi
    sleep 0.1
  done
  echo "stub model did not start" >&2
  exit 1
}

make_workspace() {
  local dir="$1"
  mkdir -p "$dir/ws" "$dir/home"
  cat > "$dir/ws/crush.json" <<JSON
{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": "http://127.0.0.1:$port/v1", "api_key": "test",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 200000, "default_max_tokens": 4096}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}
JSON
  git -C "$dir/ws" init -q
  git -C "$dir/ws" add -A
  GIT_AUTHOR_NAME=Proof GIT_AUTHOR_EMAIL=proof@example.invalid \
    GIT_COMMITTER_NAME=Proof GIT_COMMITTER_EMAIL=proof@example.invalid \
    git -C "$dir/ws" commit -q -m "fixture workspace"
}

start_star() {
  local dir="$1"
  tmux kill-session -t "$SESSION" 2>/dev/null || true
  tmux new-session -d -s "$SESSION" -x 170 -y 45 \
    "cd '$dir/ws' && env HOME='$dir/home' \
      XDG_CONFIG_HOME='$dir/home/.config' \
      XDG_DATA_HOME='$dir/home/.local/share' \
      CRUSH_GLOBAL_CONFIG='$dir/home/.config/crush' \
      CRUSH_GLOBAL_DATA='$dir/home/.local/share/crush' \
      TERM=xterm-256color COLORTERM=truecolor '$binary' 2>'$dir/stderr.log'"
}

capture() {
  tmux capture-pane -t "$SESSION" -p | sed 's/[[:space:]]*$//'
}

save_screen() {
  local out="$1"
  capture > "$here/captures/$out"
}

wait_for() {
  local needle="$1" timeout="${2:-40}"
  local i
  for i in $(seq 1 $((timeout * 10))); do
    if capture | grep -qF -- "$needle"; then return 0; fi
    sleep 0.1
  done
  echo "timed out waiting for: $needle" >&2
  capture | tail -30 >&2
  return 1
}

wait_gone() {
  local needle="$1" timeout="${2:-20}"
  local i
  for i in $(seq 1 $((timeout * 10))); do
    if ! capture | grep -qF -- "$needle"; then return 0; fi
    sleep 0.1
  done
  echo "timed out waiting for $(printf %q "$needle") to go away" >&2
  return 1
}

ready_landing() {
  # Let the first frame settle and dismiss any first-run prompt overlay.
  sleep 2
  tmux send-keys -t "$SESSION" Escape
  sleep 1
}

type_prompt() {
  tmux send-keys -t "$SESSION" -l "$1"
  sleep 0.6
  tmux send-keys -t "$SESSION" Enter
}

open_palette() {
  tmux send-keys -t "$SESSION" C-p
  sleep 0.4
}

palette_pick() {
  open_palette
  tmux send-keys -t "$SESSION" -l "$1"
  sleep 0.5
  tmux send-keys -t "$SESSION" Enter
  sleep 0.8
}

# 1. Plan mode through the commands palette (/plan). The candidate prompt asks
# to create a file. Plan must hide write/bash and leave the file absent.
plan() {
  local d="$root/plan"
  make_workspace "$d"
  start_stub "$here/captures/plan-requests.jsonl"
  start_star "$d"
  ready_landing
  palette_pick "plan"
  wait_for "PLAN MODE" 20
  wait_gone "Commands" 5
  sleep 1.5
  save_screen "plan-after-palette.txt"
  type_prompt "CREATE_FILE plan proof"
  wait_for "CREATE_FILE finished" 40
  sleep 0.5
  save_screen "plan-write-attempt.txt"
  if [ -f "$d/ws/mode-proof.txt" ]; then
    echo "PLAN_MODE_BUG: file was created" > "$here/captures/plan-file-check.txt"
  else
    echo "plan mode: mode-proof.txt was NOT created" > "$here/captures/plan-file-check.txt"
  fi
}

# 2. Sysadmin mode through the palette (/toggle_sysadmin) with the same
# CREATE_FILE prompt: write tool is present and the file is created.
sysadmin_write() {
  local d="$root/sysadmin-write"
  make_workspace "$d"
  start_stub "$here/captures/sysadmin-write-requests.jsonl"
  start_star "$d"
  ready_landing
  palette_pick "sysadmin"
  wait_for "SYSADMIN MODE" 20
  wait_gone "Commands" 5
  sleep 1.5
  save_screen "sysadmin-healthy.txt"
  type_prompt "CREATE_FILE sysadmin proof"
  wait_for "CREATE_FILE finished" 40
  sleep 0.5
  save_screen "sysadmin-write-created.txt"
  {
    echo "sysadmin mode: mode-proof.txt:"
    cat "$d/ws/mode-proof.txt" 2>&1 || true
  } > "$here/captures/sysadmin-file-check.txt"
}

# 3. Yeehaw mode through the palette (/yeehaw) from the landing screen, where
# there is no session yet. It must arm (horse lane) and then autopilot must run
# a second model request and a second primary turn after the first answer.
yeehaw() {
  local d="$root/yeehaw"
  make_workspace "$d"
  start_stub "$here/captures/yeehaw-requests.jsonl"
  start_star "$d"
  ready_landing
  palette_pick "yeehaw"
  wait_for "YEEHAW MODE" 20
  wait_gone "Commands" 5
  sleep 1.2
  save_screen "yeehaw-armed.txt"
  type_prompt "AUTOPILOT_TEST"
  wait_for "Second turn after autopilot" 60
  sleep 1.5
  save_screen "yeehaw-autopilot.txt"
}

# 4. Sysadmin keeps its block-list bypass: curl is a dangerous command in plain
# mode but runs in sysadmin mode. Run the same prompt in plain and sysadmin.
plain_danger() {
  local d="$root/plain-danger"
  make_workspace "$d"
  start_stub "$here/captures/plain-danger-requests.jsonl"
  start_star "$d"
  ready_landing
  type_prompt "DANGEROUS_ECHO plain proof"
  wait_for "DANGEROUS_ECHO finished" 40
  sleep 0.5
  save_screen "plain-danger.txt"
}

sysadmin_danger() {
  local d="$root/sysadmin-danger"
  make_workspace "$d"
  start_stub "$here/captures/sysadmin-danger-requests.jsonl"
  start_star "$d"
  ready_landing
  palette_pick "sysadmin"
  wait_for "SYSADMIN MODE" 20
  wait_gone "Commands" 5
  sleep 1.5
  type_prompt "DANGEROUS_ECHO sysadmin proof"
  wait_for "DANGEROUS_ECHO finished" 40
  sleep 0.5
  save_screen "sysadmin-danger.txt"
}

# 5. Yeehaw picked from the mode menu also arms the horse and stays on the
# session (not workspace-wide) after the autopilot ends.
yeehaw_menu() {
  local d="$root/yeehaw-menu"
  make_workspace "$d"
  start_stub "$here/captures/yeehaw-menu-requests.jsonl"
  start_star "$d"
  ready_landing
  tmux send-keys -t "$SESSION" M-m
  sleep 0.4
  tmux send-keys -t "$SESSION" 3
  sleep 1.2
  save_screen "yeehaw-menu-armed.txt"
  type_prompt "AUTOPILOT_TEST"
  wait_for "Second turn after autopilot" 60
  sleep 1.5
  save_screen "yeehaw-menu-autopilot.txt"
}

plan
sysadmin_write
yeehaw
plain_danger
sysadmin_danger
yeehaw_menu

echo "done: $here/captures"
