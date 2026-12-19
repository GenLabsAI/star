# Cloud run writer proof

This local proof runs `internal/threads` cloud writer tests against a local
stand-in for `api.genlabs.dev` at GenlabsAPI main `ae9dd0c`.

The stand-in serves only loopback `127.0.0.1` and uses fake credentials. No
production key is set or read.

## Routes checked against GenlabsAPI `ae9dd0c`

Present on the deployed backend:

- `POST /deca/v1/threads` — body `{"project_key","source","title"}`
- `GET /deca/v1/threads`
- `GET /deca/v1/threads/<id>`
- `POST /deca/v1/threads/<id>/events` — body `{"events":[{"sequence","kind","payload"}]}`
- `POST /deca/v1/threads/<id>/runs` — body `{"machine","model"}`
- `PATCH /deca/v1/runs/<id>` — body `{"state"}`
- `GET /deca/v1/runs`

Missing on the deployed backend (the writer falls back to thread events):

- `POST /deca/v1/runs/<parent_run_id>/helpers` — body `{"name": string}`
- `PATCH /deca/v1/helpers/<helper_id>` — body `{"state": string}`
- `GET /deca/v1/runs/<parent_run_id>/helpers`
- `POST /deca/v1/runs/<run_id>/heartbeat` — body `{"lease_seconds": int}`

## Run it

```sh
env -u DECA_API_KEY -u DECA_SESSION_ID -u DECA_AGENT_WORKER_TOKEN \
  -u MEMORY_TOKEN_SECRET -u RUN_TOKEN_SECRET \
  python3 artifacts/cloud-run-writer/local_backend.py --port 8973 &
```

Then run the cloud writer tests against the local backend:

```sh
STAR_CLOUD_WRITER_BACKEND_URL=http://127.0.0.1:8973 \
STAR_CLOUD_WRITER_SESSION=sid-local \
STAR_CLOUD_WRITER_API_KEY=key-local \
  go test ./internal/threads -count=1 -run 'TestCloudWriter|TestSweepStale' -v
```

The kill test starts a child process that writes a cloud thread and run,
appends a message and heartbeats, kills it, waits for the lease to expire,
and proves `SweepStaleRuns` marks the run `failed`.
