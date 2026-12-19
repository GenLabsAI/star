# Cloud run writer proof

This proof runs the `internal/threads` cloud writer from the Star branch
against the real GenlabsAPI routes from `main` commit `29e39e3`, served
locally on loopback with its own local Postgres. No production secret is set
or read.

## What runs locally

- **Backend:** GenlabsAPI `29e39e3`, started with `env -i` and only local
  database values (`DBUSER=local`, `DBPASS=localpass`, `DB_NAME=star_local`,
  `DB_HOST=127.0.0.1`, `DB_PORT=55432`). All production keys are unset,
  including `DECA_API_KEY`, `DECA_SESSION_ID`, `DECA_AGENT_WORKER_TOKEN`,
  `AXIOM_TOKEN`, `RUN_TOKEN_SECRET`, `MEMORY_TOKEN_SECRET` and `STRIPE_KEY`.
  It listens on `http://127.0.0.1:8000`, never `api.genlabs.dev`.
- **Database:** local PostgreSQL 16 started from the embedded binaries in
  `backend/pg`, data in `backend/pgdata`. The API creates the thread, run,
  helper and event tables at import. A local test account and session/key
  exist only in that database (`star-local-test@example.test`).
- **Star client:** `realrun` in this folder calls `threads.NewClient` and
  `threads.NewCloudWriter` with the local backend URL, local session and local
  key. It runs `StartTurn`, writes the user prompt, creates/updates/lists a
  helper, sends the lease heartbeat with the default 15 second interval and
  60 second lease, writes the assistant reply, settles the run, and runs the
  stale sweep.

## What the real routes did

- `POST /deca/v1/threads` -> 201, thread `source=cloud` owned by the local
  test user.
- `POST /deca/v1/threads/<id>/runs` -> 201, run token minted.
- `POST /deca/v1/threads/<id>/events` -> 200 for prompt, heartbeat markers and
  reply.
- `POST /deca/v1/runs/<run_id>/helpers` -> 201, real `DecaHelperRuns` row.
- `PATCH /deca/v1/helpers/<helper_id>` -> 200, state `running` then `done`.
- `GET /deca/v1/runs/<run_id>/helpers` -> 200.
- `POST /deca/v1/runs/<run_id>/heartbeat` -> 200, `last_heartbeat_at` and
  `lease_expires_at` moved forward in `DecaRuns`.
- `PATCH /deca/v1/runs/<run_id>` -> 200, final `done` and then `failed` for the
  killed run with `ended_at` set.

## Frames and rerun

Frames from the terminal run and database checks are in `frames/`.
`*-db.txt` and `run-*.log` are raw output; `*-frame.txt` are tmux pane
captures. `dbcheck.py` queries the local Postgres rows for a thread.

```sh
# Live run: heartbeats at 22:56:56, 22:57:11 and 22:57:26 extended the lease.
STAR_CLOUD_WRITER_BACKEND_URL=http://127.0.0.1:8000 \
STAR_CLOUD_WRITER_SESSION=sess-star-local-test \
STAR_CLOUD_WRITER_API_KEY=key-star-local-test \
  ./artifacts/cloud-run-writer/realrun/realrun --mode live --wait 42s

# Kill proof: start with --mode hold, kill -9 the process, wait past the
# 60 second lease, run --mode sweep, then read the failed run with ended_at.
python3 artifacts/cloud-run-writer/dbcheck.py --thread <thread-id>

# Focused tests against the same real local backend.
STAR_CLOUD_WRITER_BACKEND_URL=http://127.0.0.1:8000 \
STAR_CLOUD_WRITER_SESSION=sess-star-local-test \
STAR_CLOUD_WRITER_API_KEY=key-star-local-test \
  go test ./internal/threads -count=1 -run 'TestCloudWriter|TestSweepStale' -v
```

`local_backend.py` and the old stand-in proof remain as the earlier test that
saw 404 for helper and heartbeat routes. `realrun`, `dbcheck.py` and
`frames/` are the proof against the real `29e39e3` routes.

## Fix found by this proof

With the real heartbeat route returning 200, the writer stopped writing its
`run_heartbeat` thread event. `SweepStaleRuns` reads liveness from events
because the API does not include lease fields on thread/run reads. The run
also had no heartbeat event for the kill test. The branch now keeps the
`run_heartbeat` event on every heartbeat (and still calls the real route), and
`lastActivityForRun` also honours lease fields if a backend returns them.
