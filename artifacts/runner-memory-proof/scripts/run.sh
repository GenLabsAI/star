#!/usr/bin/env bash
# Reproduce the real-runner memory proof from scratch.
#
# One real GitHub Actions runner (GenLabsAI/opencode-action-harness,
# acp-session.yml, sealed payload unsealed with the repo's SEAL_KEY secret)
# runs the sealed ACP bridge, calls the memory tool once, and the note lands
# in the local account database through the real GenlabsAPI memory routes.
# Star then reads it back through the normal app path (memory.NewStores +
# Sync, and the TUI /memory dialog).
#
# Everything else stays on this machine: local Postgres, local GenlabsAPI
# routes, local stub model. No request goes to api.genlabs.dev. A public
# SSH tunnel (serveo.net, with a throwaway local key) exposes 127.0.0.1:$PORT
# to the runner so its relay socket and memory API calls reach the local
# backend.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
proof="$(dirname "$here")"
repo="$(cd "$proof/../.." && pwd)"
venv="${VENV:-$repo/.work/venv}"
api_root="${GENLABSAPI_ROOT:-$repo/.work/genlabsapi}"
work="${PROOF_WORK:-$repo/.work/runner-proof-work}"
port="${PORT:-18200}"
note="cloud-actions-note"
star_bin="$repo/bin/star"
gohome="$repo/.work/gohome"

mkdir -p "$proof/logs" "$proof/frames"
rm -rf "$work"
mkdir -p "$work" "$work/fixture-repo" "$work/appdata" "$work/home" "$gohome/tmp"

export PATH="/tmp/go/bin:$PATH"
export TMPDIR="$gohome/tmp" GOPATH="$gohome/go" GOCACHE="$gohome/gocache"
export PROOF_WORK="$work" GENLABSAPI_ROOT="$api_root" PORT="$port"
export PYTHONDONTWRITEBYTECODE=1

pids=()
cleanup() {
  for pid in "${pids[@]:-}"; do kill "$pid" 2>/dev/null || true; done
  pkill -f "$work/pgdata" 2>/dev/null || true
}
trap cleanup EXIT

# 1. Local Postgres schema + one @local.test account with a local trust key.
"$venv/bin/python" "$here/init_db.py" 2>/dev/null | tail -1
"$venv/bin/python" "$here/run_pg.py" > "$proof/logs/pg.log" 2>&1 &
pids+=($!)
sleep 3

# 2. Public tunnel to 127.0.0.1:$port so the GitHub runner can reach the
#    local relay and memory routes. The key is generated for this run only.
ssh-keygen -q -t ed25519 -N '' -f "$work/tunnel_key" < /dev/null
(ssh -i "$work/tunnel_key" -o StrictHostKeyChecking=no \
  -o UserKnownHostsFile=/dev/null -o IdentitiesOnly=yes \
  -o ExitOnForwardFailure=yes -o ServerAliveInterval=15 \
  -R 80:127.0.0.1:"$port" serveo.net < /dev/null \
  > "$proof/logs/tunnel.log" 2>&1) &
pids+=($!)
public_base=""
for _ in $(seq 1 60); do
  public_base="$(grep -o 'https://[a-z0-9.-]*\.serveousercontent\.com' "$proof/logs/tunnel.log" | head -1 || true)"
  [ -n "$public_base" ] && break
  sleep 0.5
done
[ -n "$public_base" ] || { echo "no public tunnel URL" >&2; exit 1; }
echo "public base: $public_base"

# 3. Real GenlabsAPI routes (memory, terminal/relay, auth, threads, cloud
#    ACP session) with the real GitHub workflow dispatch enabled.
PUBLIC_BASE="$public_base" "$venv/bin/python" "$here/serve_api.py" > "$proof/logs/api.log" 2>&1 &
pids+=($!)
for _ in $(seq 1 40); do
  curl -fsS -m 2 "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 && break
  sleep 0.5
done
curl -fsS -m 2 "http://127.0.0.1:$port/healthz" >/dev/null
curl -fsS -m 15 "$public_base/healthz" >/dev/null

# 4. Fixture git repo with github.com/acme/widget as origin (never fetched).
git -C "$work/fixture-repo" init -q -b main
git -C "$work/fixture-repo" remote add origin https://github.com/acme/widget.git
echo "# widget" > "$work/fixture-repo/README.md"
git -C "$work/fixture-repo" add README.md
git -C "$work/fixture-repo" -c user.email=local@local.test -c user.name=local commit -qm init

seed="$work/seed.json"
api_key="$(python3 -c "import json,sys;print(json.load(open(sys.argv[1]))['api_key'])" "$seed")"

# Local-only environment for Go and Star: no provider, live account or other
# GitHub credentials. The cloud base is the public tunnel so Star's
# memory_api_base in acp_init is reachable by the runner.
clean_env=(env -i PATH="/tmp/go/bin:/usr/bin:/bin" HOME="$work/home" LANG=C.UTF-8
  TMPDIR="$TMPDIR" GOPATH="$GOPATH" GOCACHE="$GOCACHE"
  DECA_AGENT_API_BASE_URL="$public_base"
  DECA_API_KEY="$api_key"
  DECA_MODEL=local-stub-model
  DECA_MODEL_BASE_URL="$public_base/v1"
  DECA_MODEL_API_KEY=local-model-key)

# 5. Star TUI binary for the /memory readback frame.
if [ ! -x "$star_bin" ]; then
  (cd "$repo" && go build -o bin/star .) > "$proof/logs/star_build.log" 2>&1
fi

# 6. Real Star cloud turn (internal/cloud RunCloudSession). The backend
#    dispatches the real harness workflow; the runner attaches over the
#    tunnel, saves one memory note through the sealed bridge's memory tool,
#    and streams the ACP result back.
(cd "$repo" && "${clean_env[@]}" CLOUD_TIMEOUT_S=600 \
  timeout 600 go run ./artifacts/runner-memory-proof/cloudrun \
  > "$proof/logs/cloudrun.log" 2>&1)

# 7. Account rows: session + real GitHub workflow run id, memory export, DB.
"$venv/bin/python" - "$work" > "$proof/logs/db_session.txt" <<'PY'
import os, sys, psycopg2
work = sys.argv[1]
conn = psycopg2.connect(dbname="postgres", user="postgres.local", password="localpass",
                        host=os.path.join(work, "pgdata"), port="5432")
cur = conn.cursor()
cur.execute('SELECT session_id, workflow_run_id, relay_url, created_at FROM "public"."deca_terminal_sessions" ORDER BY created_at DESC LIMIT 1')
for row in cur.fetchall():
    print(" | ".join(str(v) for v in row))
PY
session_id="$(cut -d'|' -f1 "$proof/logs/db_session.txt" | tr -d ' ')"
run_id="$(cut -d'|' -f2 "$proof/logs/db_session.txt" | tr -d ' ')"
echo "cloud session: $session_id workflow run: $run_id"

curl -fsS -m 10 -H "Authorization: Bearer $api_key" \
  "http://127.0.0.1:$port/deca/v1/memory/export?project_key=github.com/acme/widget&include_global=true" \
  | python3 -m json.tool > "$proof/logs/api_export.json"
"$venv/bin/python" - "$work" > "$proof/logs/db_notes.txt" <<'PY'
import os, sys, psycopg2
work = sys.argv[1]
conn = psycopg2.connect(dbname="postgres", user="postgres.local", password="localpass",
                        host=os.path.join(work, "pgdata"), port="5432")
cur = conn.cursor()
cur.execute('SELECT user_id, scope, project_key, name, version, body, updated_at FROM "public"."DecaMemoryNotes" ORDER BY updated_at')
for row in cur.fetchall():
    print(" | ".join(str(v) for v in row))
PY

# 8. Let the bridge finish its post-turn state save and snapshot, then end
#    the relay session so it exits cleanly and the workflow job finishes
#    instead of idling for its 20-minute follow-up window.
sleep 12
curl -fsS -m 10 -X POST -H "X-Local-Control: $(cat "$work/control_token")" \
  "http://127.0.0.1:$port/local/close-relay/$session_id" > "$proof/logs/close_relay.log"

# 9. Wait for the real workflow run to finish, then keep its facts and the
#    bridge step excerpt that shows the memory tool call.
for _ in $(seq 1 150); do
  curl -fsS -m 15 -H "Authorization: Bearer $GITHUB_TOKEN" \
    "https://api.github.com/repos/GenLabsAI/opencode-action-harness/actions/runs/$run_id" \
    > "$proof/logs/github_run.json" 2>/dev/null || true
  status="$(jq -r '.status // empty' "$proof/logs/github_run.json" 2>/dev/null || true)"
  [ "$status" = "completed" ] && break
  sleep 2
done
jq -r '{id, html_url, status, conclusion, created_at, run_started_at, updated_at, head_sha, event, name}' \
  "$proof/logs/github_run.json" > "$proof/logs/github_run_summary.json"
curl -fsS -m 15 -H "Authorization: Bearer $GITHUB_TOKEN" \
  "https://api.github.com/repos/GenLabsAI/opencode-action-harness/actions/runs/$run_id/jobs" \
  | jq -r '.jobs[] | "\(.name) \(.conclusion)", (.steps[] | "  \(.number) \(.name) \(.conclusion) \(.started_at) -> \(.completed_at)")' \
  > "$proof/logs/workflow_steps.txt"
curl -fsSL -m 60 -H "Authorization: Bearer $GITHUB_TOKEN" \
  "https://api.github.com/repos/GenLabsAI/opencode-action-harness/actions/runs/$run_id/logs" \
  -o "$work/runlogs.zip"
rm -rf "$work/runlogs" && mkdir -p "$work/runlogs"
( cd "$work/runlogs" && unzip -q "$work/runlogs.zip" )
bridge_log="$(grep -rl "Run ACP bridge" "$work/runlogs" | head -1 || true)"
if [ -z "$bridge_log" ]; then
  bridge_log="$(grep -rl "bridge: connected to relay" "$work/runlogs" | head -1 || true)"
fi
[ -n "$bridge_log" ] || { echo "no bridge step log found" >&2; exit 1; }
{
  echo "# workflow run: https://github.com/GenLabsAI/opencode-action-harness/actions/runs/$run_id"
  echo "# source step log: $(basename "$bridge_log")"
  grep -n "unsealed ->\|bridge: connected\|memory tool configured\|bridge: config\|tool_call\|tool_call_update\|Saved repo note\|prompt complete\|relay closed" "$bridge_log" \
    | sed -E 's/^[0-9]+://' | cut -c1-700 | head -80
} > "$proof/logs/workflow_bridge_excerpt.log"

# 10. Read back through the normal Star app path (memory.NewStores + Sync).
(cd "$repo" && "${clean_env[@]}" \
  DECA_AGENT_API_BASE_URL="http://127.0.0.1:$port" \
  timeout 180 go run ./artifacts/memory-cloud-end-to-end/readback \
  "$work/fixture-repo" "$work/appdata" "$note" "real GitHub Actions cloud runner" \
  > "$proof/logs/readback.log" 2>&1)

# 11. Real Star TUI on the same project: sync at app start, then /memory.
PROOF_WORK="$work" STAR_BIN="$star_bin" FIXTURE_REPO="$work/fixture-repo" \
  API_BASE="http://127.0.0.1:$port" MODEL_PORT="$port" PROOF_NOTE="$note" \
  "$venv/bin/python" "$here/tui_readback.py" > "$proof/logs/tui_readback.log" 2>&1

echo "proof complete"
