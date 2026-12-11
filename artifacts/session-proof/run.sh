#!/usr/bin/env bash
# Prove the thread read-only rule on the real Star TUI.
#
#   bin/star-baseline  Star built from HEAD before the change (the "older
#                      version" that writes threads without a machine).
#   bin/star           Star built from this branch.
#   stub_model.py      the model; Star, its tools, its TUI are the real binary.
#
# Scenarios:
#   1. a thread made by the older version opens and takes a real turn;
#   2. a thread whose directory was deleted is refused by the older version
#      and continues in a recreated directory with the fix;
#   3. a thread made on another machine (hostname other-laptop) stays listed,
#      says which machine it came from, and is read-only.
#
# Everything lands in artifacts/session-proof/frames/.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
work="$repo/.proofwork/session-proof"
frames="$here/frames"
port="${PORT:-8982}"
star="$repo/bin/star"
base="$repo/bin/star-baseline"
py="$repo/.toolchain/py/bin/python"

rm -rf "$work" "$frames"
mkdir -p "$work/home" "$work/logs" "$work/old-thread" "$work/lost-dir" "$work/other-laptop" "$frames"

export PROOF_HOME="$work/home"
export PROOF_PATH="$repo/bin:/usr/local/bin:/usr/bin:/bin"
export HOME="$PROOF_HOME"
export XDG_CONFIG_HOME="$PROOF_HOME/.config"
export XDG_DATA_HOME="$PROOF_HOME/.local/share"
export CRUSH_GLOBAL_CONFIG="$PROOF_HOME/.config/crush"
export CRUSH_GLOBAL_DATA="$PROOF_HOME/.local/share/crush"

config() {
  cat > "$1/crush.json" <<JSON
{
  "options": {
    "disable_default_providers": true,
    "disable_provider_auto_update": true,
    "disable_notifications": true
  },
  "permissions": {"allowed_tools": ["bash", "view", "grep", "glob", "ls"]},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": "http://127.0.0.1:$port/v1", "api_key": "test",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 200000, "default_max_tokens": 4096}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}
JSON
}

config "$work/old-thread"
config "$work/lost-dir"
config "$work/other-laptop"
# A user-scoped config marks the install onboarded, so the first-run model
# picker does not cover the screen.
mkdir -p "$CRUSH_GLOBAL_CONFIG"
config "$CRUSH_GLOBAL_CONFIG"

"$py" "$here/stub_model.py" "$port" "$work/logs/stub-requests.jsonl" &
stub=$!
trap 'kill $stub 2>/dev/null || true' EXIT
sleep 1

# makes a thread with the given binary and prints its session id
make_thread() {
  local bin="$1" dir="$2" prompt="$3"
  ( cd "$dir" && "$bin" run -y -q "$prompt" ) > "$work/logs/$(basename "$dir")-create.log" 2>&1
  ( cd "$dir" && "$bin" session list --json ) | "$py" -c 'import json,sys; print(json.load(sys.stdin)[0]["uuid"])'
}

schema() {
  "$py" - "$1" <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
cols = [r[1] for r in db.execute("PRAGMA table_info(sessions)")]
print("columns:", ", ".join(cols))
if "machine" not in cols:
    print("no machine/working_dir columns: written by the older version")
    sys.exit(0)
for row in db.execute("SELECT id, machine, working_dir FROM sessions WHERE parent_session_id IS NULL"):
    print("row:", row)
PY
}

echo "== 1. a thread from the older version =="
old_id="$(make_thread "$base" "$work/old-thread" "hello from the older star")"
echo "thread: $old_id"
schema "$work/old-thread/.crush/crush.db" | tee "$frames/00-old-thread-before.txt"

sleep 3
"$py" "$here/drive.py" --star "$star" --cwd "$work/old-thread" --open-from-list \
  --ready-text "hello from the older star" \
  --prompt "Where is this thread working?" --expect "Done. I ran" \
  --frame "$frames/01-old-thread-turn.txt" --cast "$frames/01-old-thread-turn.cast"

echo "after the turn:"
schema "$work/old-thread/.crush/crush.db" | tee "$frames/01-old-thread-db.txt"

echo "== 2. a thread whose directory was deleted =="
# The thread's database lives outside the project, as it does when the user
# sets data_directory, so deleting the project keeps the thread.
lost_data="$work/data-lost"
config "$work"
( cd "$work/lost-dir" && "$star" run -y -q --data-dir "$lost_data" "hello from a directory that will be deleted" ) \
  > "$work/logs/lost-dir-create.log" 2>&1
lost_id="$( "$star" session list --json --data-dir "$lost_data" \
  | "$py" -c 'import json,sys; print(json.load(sys.stdin)[0]["uuid"])' )"
echo "thread: $lost_id"
schema "$lost_data/crush.db" | tee "$frames/02-deleted-dir-thread.txt"
rm -rf "$work/lost-dir"
echo "directory deleted: $(test -d "$work/lost-dir" && echo exists || echo gone)"

# The older version refuses to start in a directory that is gone. A pty is
# used so the refusal is the one a user sees, not the no-terminal message.
set +e
script -qec "'$base' --cwd '$work/lost-dir' --data-dir '$lost_data' --session '$lost_id'" /dev/null \
  > "$frames/02-deleted-dir-old-version.txt" 2>&1
oldrc=$?
set -e
echo "older version exit: $oldrc" >> "$frames/02-deleted-dir-old-version.txt"
echo "older version exit: $oldrc"

sleep 2
"$py" "$here/drive.py" --star "$star" --cwd "$work" --star-cwd "$work/lost-dir" --data-dir "$lost_data" --open-from-list \
  --ready-text "hello from a directory that will be deleted" \
  --prompt "Where is this thread working now?" --expect "Done. I ran" \
  --frame "$frames/03-deleted-dir-recreated.txt" --cast "$frames/03-deleted-dir-recreated.cast"

{ echo "\$ ls -la $work/lost-dir"; ls -la "$work/lost-dir"; } | tee "$frames/03-deleted-dir-listing.txt"

echo "== 3. a thread from another machine =="
# Star runs under the hostname other-laptop, so the thread records that
# machine as its own. This is the row another laptop writes.
unshare -u --map-root-user bash -c "hostname other-laptop; cd '$work/other-laptop' && '$star' run -y -q 'hello from the other laptop'" \
  > "$work/logs/other-laptop-create.log" 2>&1
foreign_json="$( cd "$work/other-laptop" && unshare -u --map-root-user bash -c "hostname other-laptop; '$star' session list --json" )"
foreign_id="$( printf '%s' "$foreign_json" | "$py" -c 'import json,sys; print(json.load(sys.stdin)[0]["uuid"])' )"
echo "thread: $foreign_id"
schema "$work/other-laptop/.crush/crush.db" | tee "$frames/04-foreign-db.txt"

sleep 3
"$py" "$here/drive.py" --star "$star" --cwd "$work/other-laptop" --open-from-list \
  --dialog-expect "from other-laptop" \
  --dialog-frame "$frames/05-sessions-list.txt" \
  --ready-text "hello from the other laptop" \
  --prompt "Where is this thread working?" --expect "This thread is from other-laptop" \
  --frame "$frames/06-foreign-read-only.txt" --cast "$frames/06-foreign-read-only.cast"

cp "$work/logs/stub-requests.jsonl" "$frames/07-model-requests.jsonl"

echo "== done =="
