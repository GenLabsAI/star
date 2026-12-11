# Account threads and runs in Star (#52, step 2)

Star now writes every conversation to the GenLabs account as a **thread**,
and every turn as a **run** — on the laptop and in the cloud. Signed in,
the laptop copy is no longer the only copy. Signed out, nothing is sent
and the local store behaves exactly as before.

Proof ran against the live service, `https://api.genlabs.dev`, commit
`2fe6016` of `GenLabsAI/GenlabsAPI` `main`. The raw replies are in
`live/`.

## What changed

| Piece | Where | What it does |
| --- | --- | --- |
| API client | `internal/threads/api.go` | Threads, append-only events, runs, run tokens, the 409 stale retry. |
| Recorder | `internal/threads/recorder.go` | One thread per session, one run per turn, a cursor file per session, queued appends that never drop or duplicate an event. |
| Message hook | `internal/threads/message.go` | Appends each message as it is created or finished, not at the end of the turn. |
| App wiring | `internal/app/threads.go`, `internal/app/app.go` | Wraps the message store, watches run completions, permission requests and questions, and flushes on shutdown. |
| Cloud | `internal/workspace/app_workspace_cloud.go` | A cloud turn creates its thread with `source=cloud` and its run before the prompt lands, so it writes the same records as a local turn. |
| Sign-in | `internal/cloud/session.go` | `SessionCredential()` exposes the saved `star login` session. `DECA_SESSION_ID` or `DECA_API_KEY` also count as signed in. |

Nothing in the SQLite schema, the session store or the message store
changed. An old local thread keeps its rows; the account gets a new
thread with the events of the next turn.

## What the proof shows

### 1. A real local turn, written as it happens

```sh
star-core --data-dir <data> run "Reply with the single word READY. Do not use any tools."
# -> READY
```

`live/local-ready.json`, read back from the live API:

```
thread 4ead4683  source=local  state=active  last_sequence=2
  run 362235f3  state=done  machine=2a9e7br45r  model=deca-2.6-mini
  event 1  message  user       "Reply with the single word READY..."
  event 2  message  assistant  "READY"
```

The prompt event was written before the model answered; the run moved
`created -> running -> done`. The model was the real Deca gateway
(`deca-2.6-mini`), not a stub.

### 2. A helper inside the run

```sh
star-core run -m deca/deca-2.6-pro \
  "Use the agent tool once with prompt 'Reply with the single word BLUE' and access read. After it returns, reply DONE."
# -> DONE
```

`live/local-helper.json`:

```
thread 6c7d6699  source=local  last_sequence=7
  run bb178c9e  state=done  model=deca-2.6-pro
  event 1  message     user    the prompt
  event 2  helper_run  New Agent Session  created  parent bb178c9e
  event 3  helper_run  New Agent Session  running  parent bb178c9e
  event 4  helper_run  New Agent Session  done     parent bb178c9e
  event 5..7  message  tool call, tool result, "DONE"
```

**Gap found on the live API.** `DecaHelperRuns` exists and is migrated,
but the deployed commit has **no HTTP route** to it. I checked every
likely path with `OPTIONS`, which answers `404` only when no route
exists:

```
OPTIONS /deca/v1/runs/<id>/helpers        404
OPTIONS /deca/v1/threads/<id>/helpers     404
OPTIONS /deca/v1/helper-runs              404
OPTIONS /deca/v1/runs/<id>                200  allow: PATCH
OPTIONS /deca/v1/threads/<id>             200  allow: GET, HEAD
```

So a helper's state cannot be written to `DecaHelperRuns` from a client
today. It travels as an append-only `helper_run` event in the parent
run's thread instead, which keeps the state with no app attached and is
visible on the thread read. When a helper route lands, the recorder can
switch to it without changing the thread or run records.

### 3. An old local thread still opens

Made **before this change**, by the base commit `58a8073d` binary:

```sh
star-core-base --data-dir <old-data> run "Reply with just the number 41."
# -> 41   (no threads folder, no account record)
```

Then opened by the new binary, signed in:

```sh
star-core --data-dir <old-data> run -C "Add 1 to the number you last gave..."
# -> 42
```

`live/old-thread.json`:

```
thread 5d653f89  source=local  last_sequence=2
  run 28ddb8ee  state=done
  event 1  message  user       "Add 1 to the number you last gave..."
  event 2  message  assistant  "42"
```

The local SQLite row set still holds the two old messages verbatim
(`41` prompt and answer); the model answered `42`, so it read them. The
account thread holds only the new turn: nothing was back-filled,
rewritten or lost.

### 4. A real cloud run, from the same account

Run through the same code path `/cloud` uses
(`AppWorkspace.AgentRunCloud`), driver in `cloudproof/main.go`:

```
session=53da3ad6  thread_signed_in=true
Cloud session created cloudSession=fc506a16...
result=done  run_error=""
```

`live/cloud-turn.json`:

```
thread 1f28d4ab  source=cloud  last_sequence=2
  run 1582956f  state=done  machine=2a9e7br45r  model=deca-2.6-mini
  event 1  message  user       "Reply with the single word CLOUD..."
  event 2  message  assistant  "[orb] setup done: Star: environment ready ... CLOUD"
```

The thread source is `cloud`, the run is in the same account `GET
/threads` and `GET /runs` lists, and the transcript was written from the
streamed cloud turn. A second cloud turn (`bdf8efc4`, run `3e4f0be3`)
did the same.

The first two cloud attempts (one from the TUI with `/cloud on`) failed
before the agent ran: the GitHub Actions runner started 90 s after the
session was created and the relay answered `Session not found`, or the
runner never announced readiness within the client's 45 s window. The
retry on a warmer queue connected and finished. That is the relay's cold
start, not the thread code; the failed attempts still recorded their run
as `failed`.

## Checks

- `go build ./...` — OK.
- `go test ./internal/threads -count=1` — 11 tests pass: append-as-it-happens, no duplicate on repeated terminal updates, reload from events, the real 409 stale retry, every run state, the runs list, the cloud run token scope, signed-out silence (no request at all), cursor survives reload, helper state on the parent thread, and a helper session never making its own thread.
- `gofmt -l` — clean.

## What is not proven

- No direct database access: every record was read back through the
  account API (`GET /deca/v1/threads/<id>`), not with a Postgres
  credential.
- Signed-out silence is proven by the unit test (zero requests) and by
  inspection, not by a packet capture on the live host.
- The cloud runner does not receive `thread_id`/`run_token` in its init
  frame; the cloud turn's records are written by the client as the turn
  streams back. A runner that writes its own events needs a deployed
  harness change.
- No screen work: no list, attach, `/cloud` UI, resume or sharing
  (#48 and the rest are next, on these records).

## How to repeat

```sh
# Build
go build -o /tmp/star-core .

# Signed in: a saved `star login`, DECA_SESSION_ID, or DECA_API_KEY
star-core --data-dir /tmp/proof run "Reply with the single word READY."
# The new thread id is in /tmp/proof/threads/<session>.json
curl -H "Authorization: Bearer $DECA_API_KEY" \
  "https://api.genlabs.dev/deca/v1/threads/<thread_id>?events=50"

# Cloud, same path as /cloud
go run ./artifacts/account-threads/cloudproof -data /tmp/proof-cloud \
  -prompt "Reply with the single word CLOUD."
```
