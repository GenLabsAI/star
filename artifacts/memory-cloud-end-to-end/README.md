# Cloud memory end to end (local proof)

Proof for GenLabsAI/star#52: a cloud run writes an account memory note, and
the account reads that note back through the normal Star app path.

**Everything ran on 127.0.0.1 against a local Postgres.** No request went to
`api.genlabs.dev`, no live account was touched, no production secret was
read, and no provider or GitHub call was made.

## What is real and what is a local stand-in

| Part | In this proof |
| --- | --- |
| GenlabsAPI routes (memory PUT/export, ACP session create, terminal relay, auth) | Real code from the GenlabsAPI clone (`GENLABSAPI_ROOT`, main `9a4e74d`), served by `scripts/serve_api.py` |
| Star cloud client (`internal/cloud` `RunCloudSession`, `acp_init` with `memory_token`, relay stream, ACP transcript) | Real Star code, driven by `cloudrun/main.go` |
| Star memory app path (`memory.NewStores`, `Sync`, `List`, `Get`, `Index`) and the `/memory` dialog in the TUI | Real Star code (`readback/main.go` and `../../../bin/star` built from this tree) |
| Account database | Local Postgres (pgserver, unix socket under the work dir) with one local `owner@local.test` user and a local trust key |
| GitHub workflow dispatch | Stubbed in `serve_api.py`: it records the dispatched session to `runner_input.log` instead of calling `api.github.com` |
| Cloud runner | **Local stand-in** (`scripts/cloud_runner.py`). The real bridge's memory tool lives in a sealed payload that needs `SEAL_KEY`; the plaintext bridge has no tools. This script attaches to the real local relay as the runner, reads the `acp_init` frame Star sent (model endpoint + short-lived `deca_mem_` memory token), runs the model turn, executes the `memory` tool call with that token by `PUT /deca/v1/memory/<name>` on the local API, and streams the ACP result back |
| Model | **Local stub** (`scripts/model_server.py`, OpenAI-compatible). On the first call it returns a `memory` tool call (`save`, scope `repo`, name `build-tool`); after the tool result it returns a short confirmation |

## Run it again

```bash
bash artifacts/memory-cloud-end-to-end/scripts/run.sh
```

Requires: Go toolchain, Python venv with `pgserver`, `psycopg2-binary`,
`flask`, `flask-sock`, `flask-limiter`, `cryptography`, `websockets`,
`requests`, `pyte`, `pillow`; a GenlabsAPI clone at `GENLABSAPI_ROOT`; and a
Star binary at `bin/star` (`go build -o bin/star .`, removed after the run
to save disk space). It takes about a minute and writes the logs below.

## What the logs show (run of 2026-12-20)

1. `logs/cloudrun.log` — the real Star cloud client creates an ACP session at
   `http://127.0.0.1:18100`, gets `memory_token`, `memory_project_key`
   (`github.com/acme/widget`) and `memory_api_base`, runs the turn over the
   relay, and records the assistant reply: "Saved the build tool note (pnpm)
   to account memory."
2. `logs/cloud_runner.log` — the runner stand-in received `acp_init` with
   `memory_token_prefix: deca_mem_eyJ...` (the token value is never logged),
   called the stub model, and got `200` from
   `PUT http://127.0.0.1:18100/deca/v1/memory/build-tool` with `version: 1`.
   Then the second model call returned the final text. `prompt_done`.
3. `logs/model_requests.log` — the two stub-model calls: tool call, then
   final answer after the tool result.
4. `logs/api_export_after_cloud_run.json` and
   `logs/db_notes_after_cloud_run.txt` — the account now holds note
   `build-tool`, scope `repo`, project `github.com/acme/widget`, version 1,
   body "This project builds with pnpm. Written by the cloud run (local stub
   model)." in the API export and in Postgres.
5. `logs/readback.log` — a fresh Star memory store for a project whose git
   origin is `github.com/acme/widget` runs `Sync` against the local API:
   `Refreshed: 1`, status `Synced with github.com/acme/widget.`, `List`
   contains `build-tool`, `Get` returns the pnpm body, `in_index: true`.
   `readback_ok`.
6. `frames/01-tui-memory-list.png` (+ `.txt`) — the real Star TUI started on
   the same project with `DECA_AGENT_API_BASE_URL` pointing at the local
   backend; `/memory` lists `[repo] build-tool  This project builds with
   pnpm. Written by the cloud run (local stub model).` and status `Synced
   with github.com/acme/widget.`
7. `logs/conflict-rule-tests.log` — the time rule tests for gap 1 (newer
   note wins; older kept and marked superseded; reader gets the newer body;
   index and search skip the superseded copy).

## Files

- `scripts/run.sh` — orchestrates the whole proof.
- `scripts/init_db.py`, `run_pg.py` — local Postgres schema and local account.
- `scripts/serve_api.py` — local GenlabsAPI with the real routes and the
  stubbed workflow dispatch.
- `scripts/model_server.py` — local stub model.
- `scripts/cloud_runner.py` — local stand-in cloud runner with the memory tool.
- `scripts/tui_readback.py` — drives the real Star TUI in a pty and captures
  the `/memory` dialog.
- `cloudrun/main.go` — drives one real Star `RunCloudSession` turn.
- `readback/main.go` — reads the note back through `memory.NewStores` + `Sync`.

## Not proved here

The real cloud bridge (`opencode-action-harness`) in GitHub Actions was not
run: its memory tool is only in the sealed payload (`SEAL_KEY` is not
available here), and the plaintext bridge has no memory tool yet. Proving
that path needs a real runner run; see the issue comment.
