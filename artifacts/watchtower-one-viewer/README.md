# Watchtower opens sessions in the one chat viewer (issue #48)

These screenshots come from the real, built Star core app running in a
pseudo-terminal (140x45) against a local backend. They are not mockups and
no image is composed or drawn by hand. The screen text was captured from the
running app and rendered from the app's own cells.

## Important limit: Desktop app

Star Desktop (Paseo pinned at `6d9c2f71` plus `patches/0001` to `0022`) has
no Watchtower dashboard. A search of the patched Desktop tree finds no
Watchtower screen, route or card, so there is no Desktop Watchtower dashboard
from which to open a session. The proof therefore uses the real Star core
app, which is the app that has Watchtower. Adding Watchtower to Desktop is a
new product screen and was not guessed here.

## What was run

- Binary: `go build .` from this branch (the real Star core app).
- Backend: local hub/thread stand-in on `127.0.0.1:8977`, serving the same
  thread, state, question and stream route shapes as the deployed backend.
  A local model stub on `127.0.0.1:8978` served the local turn. No request
  went to `api.genlabs.dev`; production keys were removed from the app's
  environment.
- Signed-in account: `owner@local.test` (local session credential). The
  backend reported the cloud thread role as `owner`, so the account could
  read, prompt and answer.

## Screens

| File | What it shows |
| --- | --- |
| `01-watchtower-dashboard.png` | `/watchtower`: the cloud card `Local cloud check` is waiting on a question, and the local card `Local Watchtower session` is done and unread. Both cards say `enter to open in chat`. |
| `02-local-session-chat-viewer.png` | Enter on the local card after `j`: the normal chat viewer with the local transcript (`Remember the proof word LOCAL-48.` / `OK`), the `LOCAL` badge and the normal composer. |
| `03-cloud-session-chat-viewer.png` | `/watchtower` again, then Enter on the cloud card: the same normal chat viewer in `CLOUD` mode, with the cloud transcript and the pending question `Approve local cloud check?` shown inline in the normal question form. |

## Text and scripts

- `frames/`: captured text for every step.
- `grids/`: per-cell colour grids rendered by `artifacts/render_tui.py`.
- `logs/`: local backend and model stub logs.
- `scripts/`: `local_backend.py`, `model_stub.py`, `drive.py`.

## Checks

- `go build ./...` — passed
- `go vet ./...` — passed
- `go test ./...` — passed
- `GOOS=windows go build ./...` — passed
- Focused Watchtower tests and screenshot test — passed
