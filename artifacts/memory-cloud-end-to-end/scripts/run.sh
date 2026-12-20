#!/usr/bin/env bash
# Reproduce the local-only cloud memory proof from scratch.
#
# Everything runs on 127.0.0.1 against a local Postgres. No live account,
# no api.genlabs.dev, no provider, no GitHub. The cloud runner and the
# model are local stand-ins (see README.md).
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
proof="$(dirname "$here")"
repo="$(cd "$proof/../.." && pwd)"
venv="${VENV:-/workspace/homes/90d81e77931b204d8181101f/venv}"
api_root="${GENLABSAPI_ROOT:-/workspace/homes/90d81e77931b204d8181101f/genlabsapi}"
work="${PROOF_WORK:-/workspace/homes/90d81e77931b204d8181101f/proofwork}"
port="${PORT:-18100}"
model_port="${MODEL_PORT:-18101}"
star_bin="${STAR_BIN:-$repo/bin/star}"

export TMPDIR="${TMPDIR:-/workspace/homes/90d81e77931b204d8181101f/tmp}"
export GOPATH="${GOPATH:-/workspace/homes/90d81e77931b204d8181101f/go}"
export GOCACHE="${GOCACHE:-/workspace/homes/90d81e77931b204d8181101f/gocache}"
export PATH="/tmp/go/bin:$PATH"
export XDG_RUNTIME_DIR="$TMPDIR"
export PROOF_WORK="$work" GENLABSAPI_ROOT="$api_root" PORT="$port" MODEL_PORT="$model_port"

mkdir -p "$repo/artifacts/memory-cloud-end-to-end/logs" "$repo/artifacts/memory-cloud-end-to-end/frames" "$TMPDIR"
rm -rf "$work"
mkdir -p "$work" "$work/fixture-repo" "$work/appdata"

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
sleep 4

# 2. Real GenlabsAPI routes (memory, terminal/relay, auth, threads, hub).
"$venv/bin/python" "$here/serve_api.py" > "$proof/logs/api.log" 2>&1 &
pids+=($!)
for _ in $(seq 1 40); do curl -fsS -m 2 "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 && break; sleep 0.5; done
curl -fsS -m 2 "http://127.0.0.1:$port/healthz" >/dev/null

# 3. Local stub model.
"$venv/bin/python" "$here/model_server.py" > "$proof/logs/model.log" 2>&1 &
pids+=($!)
sleep 1

# 4. Fixture git repo with github.com/acme/widget as origin (never fetched).
git -C "$work/fixture-repo" init -q -b main
git -C "$work/fixture-repo" remote add origin https://github.com/acme/widget.git
echo "# widget" > "$work/fixture-repo/README.md"
git -C "$work/fixture-repo" add README.md
git -C "$work/fixture-repo" -c user.email=local@local.test -c user.name=local commit -qm init

seed="$work/seed.json"
api_key="$(python3 -c "import json,sys;print(json.load(open(sys.argv[1]))['api_key'])" "$seed")"

# Local-only environment for Go and Star: no provider or GitHub credentials.
clean_env=(env -i PATH="$PATH" HOME="$work/home" LANG=C.UTF-8
  TMPDIR="$TMPDIR" GOPATH="$GOPATH" GOCACHE="$GOCACHE"
  DECA_AGENT_API_BASE_URL="http://127.0.0.1:$port"
  DECA_API_KEY="$api_key"
  DECA_MODEL=local-stub-model
  DECA_MODEL_BASE_URL="http://127.0.0.1:$model_port/v1"
  DECA_MODEL_API_KEY=local-model-key)
mkdir -p "$work/home"

# 5. Local stand-in cloud runner (waits for the dispatch record, then attaches
#    to the real relay).
rm -f "$work/runner_input.log" "$work/cloud_runner.log" "$work/model_requests.log" "$work/cloud_runner_ready"
"$venv/bin/python" "$here/cloud_runner.py" > "$proof/logs/cloud_runner.stdout.log" 2>&1 &
pids+=($!)

# 6. Real Star cloud turn (internal/cloud RunCloudSession) against the local backend.
(cd "$repo" && "${clean_env[@]}" timeout 120 go run ./artifacts/memory-cloud-end-to-end/cloudrun > "$proof/logs/cloudrun.log" 2>&1)
for _ in $(seq 1 40); do grep -q '"event": "prompt_done"' "$work/cloud_runner.log" 2>/dev/null && break; sleep 0.5; done
grep -q '"event": "prompt_done"' "$work/cloud_runner.log"
grep -q '"event": "memory_tool_put".*"status": 200' "$work/cloud_runner.log"

# 7. What the account backend holds now (API export and the Postgres row).
curl -fsS -m 5 -H "Authorization: Bearer $api_key" \
  "http://127.0.0.1:$port/deca/v1/memory/export?project_key=github.com/acme/widget&include_global=true" \
  | python3 -m json.tool > "$proof/logs/api_export_after_cloud_run.json"
"$venv/bin/python" - "$work" <<'PY' > "$proof/logs/db_notes_after_cloud_run.txt"
import os, sys, psycopg2
work = sys.argv[1]
conn = psycopg2.connect(dbname="postgres", user="postgres.local", password="localpass",
                        host=os.path.join(work, "pgdata"), port="5432")
cur = conn.cursor()
cur.execute('SELECT user_id, scope, project_key, name, version, body, updated_at FROM "public"."DecaMemoryNotes" ORDER BY updated_at')
for row in cur.fetchall():
    print(" | ".join(str(v) for v in row))
PY

# 8. Read back through the normal Star app path (memory.NewStores + Sync).
(cd "$repo" && "${clean_env[@]}" timeout 120 go run ./artifacts/memory-cloud-end-to-end/readback \
  "$work/fixture-repo" "$work/appdata" build-tool > "$proof/logs/readback.log" 2>&1)

# 9. The real Star TUI on the same project: sync at app start, then /memory.
PROOF_WORK="$work" STAR_BIN="$star_bin" FIXTURE_REPO="$work/fixture-repo" API_BASE="http://127.0.0.1:$port" MODEL_PORT="$model_port" \
  "$venv/bin/python" "$here/tui_readback.py" > "$proof/logs/tui_readback.log" 2>&1

# 10. Conflict-rule proof (unit tests for the time rule).
(cd "$repo" && "${clean_env[@]}" go test ./internal/memory -run 'Conflict|Newer|AccountNewer|LocalReplace' -v -count=1 > "$proof/logs/conflict-rule-tests.log" 2>&1)

cp "$work/cloud_runner.log" "$proof/logs/cloud_runner.log"
cp "$work/model_requests.log" "$proof/logs/model_requests.log"
python3 - "$work/runner_input.log" "$proof/logs/runner_dispatch.redacted.jsonl" <<'PY'
import json, sys
with open(sys.argv[1]) as src, open(sys.argv[2], "w") as dst:
    for line in src:
        entry = json.loads(line)
        if entry.get("session_token"):
            entry["session_token"] = "(redacted)"
        dst.write(json.dumps(entry) + "\n")
PY

echo "proof complete"
