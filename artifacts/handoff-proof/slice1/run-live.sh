#!/usr/bin/env bash
# Drive the built star-core binary in a real pty and capture the status bar
# across a process restart. Produces what live-restart.txt records.
#
# Needs: go, tmux, python3. No cloud account and no network: the "cloud"
# in this proof is the session's recorded place, not a live orb.
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
WORK="$(mktemp -d)"
BIN="$WORK/star-core"

cleanup() {
  tmux kill-server 2>/dev/null
  rm -rf "$WORK"
}
trap cleanup EXIT

cd "$ROOT"
go build -o "$BIN" . || exit 1

mkdir -p "$WORK/proj" "$WORK/home" "$WORK/cfg"
cd "$WORK/proj"
git init -q .
printf '# demo project\n' > AGENTS.md
printf 'hello\n' > README.md

# A provider and a selected model, so Star opens the TUI instead of the model
# picker. The endpoint is never called: no turn runs in this proof.
cat > "$WORK/cfg/crush.json" <<'JSON'
{
  "providers": {
    "local": {
      "name": "Local",
      "type": "openai",
      "base_url": "http://127.0.0.1:9/v1",
      "api_key": "test",
      "models": [{"id": "test-model", "name": "Test Model", "context_window": 128000, "default_max_tokens": 4096}]
    }
  },
  "models": {
    "large": {"provider": "local", "model": "test-model"},
    "small": {"provider": "local", "model": "test-model"}
  }
}
JSON

export HOME="$WORK/home"
export CRUSH_GLOBAL_CONFIG="$WORK/cfg"
DATA="$WORK/proj/.crush"

run_star() { # $1 = tmux session name
  tmux new-session -d -s "$1" -x 140 -y 45 \
    "$BIN --cwd $WORK/proj --data-dir $DATA --session $SID 2>$WORK/$1.log"
  sleep 10
}

status_line() { # $1 = tmux session name
  # The first draw can land after the launch sleep; give the status bar a
  # few chances before reporting nothing.
  local tries=0 line=""
  while [ $tries -lt 4 ]; do
    line="$(tmux capture-pane -p -t "$1" | grep -E 'LOCAL|CLOUD' | head -1)"
    [ -n "$line" ] && break
    tries=$((tries + 1))
    sleep 3
  done
  printf '%s\n' "$line"
}

# First launch creates the database (and runs the migrations).
tmux new-session -d -s boot -x 140 -y 45 \
  "$BIN --cwd $WORK/proj --data-dir $DATA 2>$WORK/boot.log"
sleep 8
tmux kill-session -t boot 2>/dev/null

SID="$(python3 - "$DATA/crush.db" <<'PY'
import sqlite3, sys, time, uuid
db = sqlite3.connect(sys.argv[1])
sid, now = str(uuid.uuid4()), int(time.time())
db.execute("insert into sessions (id, title, created_at, updated_at) values (?,?,?,?)",
           (sid, "Ship the uploader retry", now, now))
# The place this session runs, as a previous process would have written it.
db.execute("""insert into session_runtime
                (session_id, where_, cloud_session_id, state, origin, updated_at)
              values (?, 'local', '', 'idle', 'laptop', ?)""", (sid, now))
db.commit()
print(sid)
PY
)"

echo "1. stored place = local"
run_star s1
status_line s1
tmux kill-session -t s1 2>/dev/null

echo
echo "2. typing /cloud in the composer"
run_star s2
tmux send-keys -t s2 "/cloud"
sleep 1
tmux send-keys -t s2 Enter
sleep 3
tmux capture-pane -p -t s2 | grep -i 'Cloud mode on' | head -1
status_line s2
python3 - "$DATA/crush.db" "$SID" <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
print("   row:", db.execute(
    "select where_, cloud_session_id, origin from session_runtime where session_id = ?",
    (sys.argv[2],)).fetchone())
PY
tmux kill-session -t s2 2>/dev/null

echo
echo "3. restart (new process, nothing in memory)"
run_star s3
status_line s3
tmux kill-session -t s3 2>/dev/null

echo
echo "4. the row also names the cloud session"
python3 - "$DATA/crush.db" "$SID" <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
db.execute("update session_runtime set cloud_session_id = '3f2a1b9c-dead-beef' where session_id = ?",
           (sys.argv[2],))
db.commit()
PY
run_star s4
status_line s4
tmux kill-session -t s4 2>/dev/null
