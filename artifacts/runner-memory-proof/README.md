# Real GitHub Actions runner memory proof

This closes the last gap of issue #52: a **real GitHub Actions runner** ran the
sealed ACP bridge with `SEAL_KEY`, called the bridge's `memory` tool once, and
the note it wrote was read back through Star's normal app path.

- Workflow run: [`Deca ACP Session #231` — run 50609069171](https://github.com/GenLabsAI/opencode-action-harness/actions/runs/50609069171) (`workflow_dispatch`, head `cae2f84`, conclusion `success`, started 2026-12-20T09:43:14Z, finished 09:44:26Z)
- Cloud relay session: `c311a9e1-75de-42e3-87ac-fcef81ae14ea`
- Note: `cloud-actions-note` (scope `repo`, version 1, project `github.com/acme/widget`, owner `owner@local.test`)
- Body: `Written by the real GitHub Actions cloud runner through the sealed bridge memory tool.`
- Star main checked before and after: `2eded2a47d4fdc570f7bbec7e12b9b310895df7b` (matches `2eded2a47`)
- Product code change: **none needed**. This directory holds proof artifacts and the reproduction scripts only.
- `api.genlabs.dev` was **not** called. The runner path needs only the local GenlabsAPI routes and local Postgres, exposed to the runner by a temporary public SSH tunnel.

## Screenshots

Real Star TUI `/memory` dialog, synced from the account memory after the run.
It shows the note written by the runner (the dialog opens with `/memory`):

![Star TUI memory dialog showing cloud-actions-note](frames/01-tui-memory-list.png)

The real GitHub Actions run page (success, 1m12s, `run-acp`):

![GitHub Actions run 50609069171](frames/02-github-actions-run.png)

## What is real and what is local

Real:

- The workflow run on GitHub-hosted `ubuntu-latest`, dispatched by Star's own cloud path (`cloud.RunCloudSession`) through the real GenlabsAPI cloud session route.
- Step 7 `Unseal harness payload` unsealed `sealed/payload.tar.seal` with the repo's `SEAL_KEY` secret on the runner.
- Step 8 `Run ACP bridge` ran the unsealed bridge. The bridge received the `acp_init` frame and registered its `memory` tool for `github.com/acme/widget`.
- The **memory write** was made by the runner's bridge `memory` tool (`PUT /deca/v1/memory/cloud-actions-note`), not by a local script or by hand.
- Star read the note back through the normal app path (`memory.NewStores` + Sync in `artifacts/memory-cloud-end-to-end/readback`, and the real Star TUI `/memory` dialog).
- The GenlabsAPI memory/relay/cloud routes are the repo's own `GenlabsAPI` code running locally on port 18200.

Local stand-ins (not a live account):

- Account backend: local Postgres with one `@local.test` owner and a local trust key. No live account or live credentials were written.
- Model: a local stub endpoint (`/v1/chat/completions`, `local-stub-model`) returns the tool call that asks for the memory save. The runner still performs the save itself through the sealed bridge's memory tool.
- Public reachability: a temporary `serveo.net` SSH tunnel (throwaway key) forwards to `127.0.0.1:18200`, so the runner can reach the relay WebSocket and the memory API.
- The harness repo was not edited. The workflow itself, as normal for this workflow, saved encrypted state/snapshot releases in `GenLabsAI/opencode-action-harness`.

## Evidence chain

1. **Workflow ran on a real runner** — `logs/github_run_summary.json`, `logs/workflow_steps.txt`:
   - Step 7 `Unseal harness payload`: success 09:43:52Z → 09:43:53Z
   - Step 8 `Run ACP bridge`: success 09:43:53Z → 09:44:20Z
   - Step 9 `Save agent state`: success 09:44:20Z → 09:44:23Z
2. **Bridge memory tool event** — `logs/workflow_memory_tool_trace.log`, `logs/workflow_bridge_excerpt.log` (from the workflow step 8 log):
   - `bridge: memory tool configured for github.com/acme/widget`
   - `tool_call` with `"title": "memory"`, `rawInput: {"action": "save", "scope": "repo", "name": "cloud-actions-note", ...}` at 09:43:58Z
   - `tool_call_update` completed with `Saved repo note "cloud-actions-note" (version 1, 86 bytes)` at 09:43:59Z
   - `prompt complete, idle up to 1200s for follow-up`, then `relay closed, saving state and exiting`
   - Tokens in the bridge config line are redacted by the bridge itself.
3. **Runner hit the account memory route** — `logs/api_requests.txt` (from `logs/api.log`):
   - `PUT /deca/v1/memory/cloud-actions-note` at 09:43:59Z → `200`
   - `POST /deca/v1/cloud/acp/session` at 09:43:17Z created the session that dispatched the workflow run.
4. **Star's cloud transcript** — `logs/cloudrun_summary.txt`, `logs/cloudrun.log`:
   - `tool_call memory {"action":"save","body":"Written by the real GitHub Actions cloud runner through the sealed bridge memory tool.","name":"cloud-actions-note","scope":"repo"}`
   - `tool_result memory Saved repo note "cloud-actions-note" (version 1, 86 bytes). It is in the user's account and will be listed for future sessions on this project.`
5. **Note present in account export and database** — `logs/api_export.json`, `logs/db_notes.txt`:
   - `cloud-actions-note`, scope `repo`, version 1, body above, updated `2026-12-20T09:43:59.388458+00:00`.
   - Session row ties `c311a9e1-75de-42e3-87ac-fcef81ae14ea` to workflow run `50609069171` (`logs/db_session.txt`).
6. **Normal app path readback** — `logs/readback.log`: list contains the note, `in_index: true`, `Refreshed: 1`, `Synced with github.com/acme/widget.`, `readback_ok: note "cloud-actions-note" from the cloud run is served by the app path`.
7. **Real TUI readback** — `frames/01-tui-memory-list.png` / `.txt`: `/memory` dialog shows `[repo] cloud-actions-note  Written by the real GitHub Actions cloud runner through the sealed bridge memory tool.` and `Synced with github.com/acme/widget.`

Secret scan over this directory found no `SEAL_KEY`, GitHub token, Deca key or token-like strings.

## Files

| Path | What it is |
| --- | --- |
| `frames/01-tui-memory-list.png` | Real Star TUI `/memory` dialog with the runner-written note |
| `frames/01-tui-memory-list.txt` | Text capture of that TUI frame |
| `frames/02-github-actions-run.png` | GitHub Actions run page, success |
| `logs/github_run.json`, `logs/github_run_summary.json` | GitHub API facts for run 50609069171 |
| `logs/workflow_steps.txt` | Job and step results/timestamps |
| `logs/workflow_memory_tool_trace.log` | Full bridge step lines for the memory tool call/update |
| `logs/workflow_bridge_excerpt.log` | Bridge step excerpt (tokens redacted) |
| `logs/api_requests.txt`, `logs/api.log` | Local GenlabsAPI request log including the runner's `PUT /deca/v1/memory/cloud-actions-note` |
| `logs/cloudrun.log`, `logs/cloudrun_summary.txt` | Real Star `RunCloudSession` transcript |
| `logs/db_session.txt`, `logs/db_notes.txt` | Session↔run id row and memory note row |
| `logs/api_export.json` | Memory export from the account route showing the note |
| `logs/readback.log` | App path readback (memory.NewStores + Sync) |
| `logs/tui_readback.log` | TUI readback assertion output |
| `logs/close_relay.log`, `logs/tunnel.log`, `logs/api.log`, `logs/pg.log` | Local services and tunnel logs |
| `scripts/run.sh` | End-to-end reproduction script |
| `scripts/serve_api.py` | Local GenlabsAPI routes + local stub model + real workflow dispatch |
| `scripts/init_db.py`, `scripts/run_pg.py` | Local schema/owner seed and Postgres launcher |
| `scripts/tui_readback.py` | Builds the real TUI frame for `/memory` |
| `cloudrun/main.go` | Driver calling Star's real `cloud.RunCloudSession` |

## How to rerun

Run `bash artifacts/runner-memory-proof/scripts/run.sh` from the Star repo root with the same environment the previous local cloud proof used: `SEAL_KEY`, `GITHUB_TOKEN` (for workflow dispatch and log download), a Python venv at `.work/venv` (psycopg2, cryptography, pyte, Pillow), the GenlabsAPI checkout at `.work/genlabsapi`, and Go 1.27 at `/tmp/go/bin` with `.work/gohome`. The script:

1. creates a local Postgres instance and one `@local.test` owner;
2. opens a temporary serveo SSH tunnel to `127.0.0.1:18200`;
3. starts the local GenlabsAPI routes with real dispatch enabled;
4. creates a fixture repo whose origin is `github.com/acme/widget`;
5. runs Star's `RunCloudSession`, which dispatches `acp-session.yml` on the real harness;
6. waits for the runner to write `cloud-actions-note`, lets the bridge finish its post-turn snapshot, then closes the relay so the job ends;
7. saves the GitHub run id, step log excerpt, export, DB rows, app path readback, and TUI `/memory` frame.

`SEAL_KEY` is only passed to the real workflow through GitHub Secrets; it is never printed or written into this directory.

## Limits

- The model is a local stub, so this proves the **runner + sealed bridge memory tool + account memory write + app readback** path, not a live model's decision to save.
- The account store is local Postgres (`owner@local.test`), not a live account, and no `api.genlabs.dev` call was made.
- Reachability used a temporary `serveo.net` tunnel; it is not part of the product path.
- Real runs created encrypted state/snapshot releases in `GenLabsAI/opencode-action-harness`:
  `agent-state-*` / `agent-snap-*` tags `d448a51fe52beeea0ae41b70843bfcc2`, `b03b76a325a4e609c6b0322595aaf3d0`, `3e849bb2e4e0cc8e2b969677a8959021`, `9b6f1f99ff1173fe7d130f3fd25e659e` (the last was an existing release updated by an earlier run). They can be removed there if not wanted.
- One intermediate run (`50608519069`) was cancelled after the relay closed during the bridge's post-turn snapshot and the job did not exit; the script now waits 12s before closing the relay. The cited run `50609069171` completed `success`.
