# Account threads and runs in Star (#52)

Star now writes every conversation to the GenLabs account as a **thread**,
and every turn as a **run**. This folder holds the proof that the Go client
follows the real API contract, including the 409 retry.

## What the proof runs

`serve_real_api.py` imports the real branch of GenLabsAPI and serves its real
Flask blueprint:

- GenLabsAI/GenlabsAPI, branch `freebuff/e9696b1f1f268113d8fbaeac` @ `1d64c944`
- `endpoints/deca/v2_5_ultra_api/routes/thread_routes.py` and
  `thread_store.py` are used unchanged.
- Only the database is a stand-in: a dict-backed store with the same rules
  (owner filter, append-only events, `MAX(sequence)`, 409
  `{"reason":"stale","current":{"last_sequence":n}}`, final run states setting
  `ended_at`).

Two Go tests talk to it:

- `TestRealAPIStaleRetryIsReal` — a second writer takes sequence 2, the
  recorder appends at 2 and gets the real 409, renumbers at 3 and appends
  once. The transcript ends `[1 2 3]` with one copy of the retried text.
- `TestRealAPIRunsAndRunToken` — create run (mints `deca_run_...`), every
  state `running → waiting → running → done`, `GET /deca/v1/runs`, and the
  token appending to its own thread but refused on another thread and on the
  account list.

## How to repeat it

```sh
# 1. A checkout of the API branch
git clone https://github.com/GenLabsAI/GenlabsAPI /tmp/GenlabsAPI
cd /tmp/GenlabsAPI
git fetch origin freebuff/e9696b1f1f268113d8fbaeac
git checkout freebuff/e9696b1f1f268113d8fbaeac

# 2. Flask for the harness (requests is imported by the API's auth routes)
python3 -m venv /tmp/venv-threads
/tmp/venv-threads/bin/pip install flask requests psycopg2-binary

# 3. Serve the real routes locally
GENLABSAPI_ROOT=/tmp/GenlabsAPI /tmp/venv-threads/bin/python \
  artifacts/account-threads/serve_real_api.py --port 8811 &

# 4. Run the proof
STAR_THREADS_API_URL=http://127.0.0.1:8811 \
  go test ./internal/threads -run TestRealAPI -v
```

Observed on this branch (see `proof-run.txt`): both tests pass, and
`GET /__state` on the harness shows the stale counter at 1 per forced
conflict and the appended sequences with no gap.

## What is not proven

The API branch is **not merged to GenlabsAPI `main`, not migrated and not
deployed**, so nothing here is proven against a live account:

- no request has reached `https://api.genlabs.dev` with a real session;
- `DecaThreads`, `DecaThreadEvents`, `DecaRuns` and `DecaHelperRuns` have not
  been created in the real database, so `RUN_TOKEN_SECRET` and the migration
  are unproven;
- the memory branch (`freebuff/766f98fabea5243f2e903523` @ `a47d4ada`) is
  still separate, so the two migrations have not run together;
- the cloud runner does receive `thread_id` and `run_token` in its init frame,
  but no runner has been observed using them, because no deployed vertex
  sends that frame.
