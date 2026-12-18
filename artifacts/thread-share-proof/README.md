# Thread share links (GenLabsAI/star#44)

A thread in the GenLabs account can now have one active link. The link has
a role: `view` reads the transcript, `comment` also adds attributed
comments, and `prompt` also adds attributed prompt events. Every link can
be turned off at once with `DELETE /deca/v1/threads/<id>/share`.

## Backend (GenLabsAPI, live)

Commits on `GenLabsAPI` `main` (deployed to `https://api.genlabs.dev`):

- `c5a3b20` — share table, store functions, routes, secret stripping, HTML view
- `50674cf` — build links on the public host instead of an internal runner host
- `fb36a37` — keep the public host when the proxy forwards a Koyeb host

Routes:

- `PUT    /deca/v1/threads/<id>/share` body `{"role": "view|comment|prompt"}`
- `GET    /deca/v1/threads/<id>/share` (owner) — active link or `null`
- `DELETE /deca/v1/threads/<id>/share` — revoke now
- `GET    /deca/v1/shared/threads/<token>` — public JSON, or HTML when
  `Accept: text/html`
- `POST   /deca/v1/shared/threads/<token>/comments` — role `comment` or `prompt`
- `POST   /deca/v1/shared/threads/<token>/prompts` — role `prompt`

The public view strips secret-looking fields, `env`/environment maps,
tokens in text, and private key blocks. Revoking makes the old token 404.

## Star

Branch base: `origin/feat/issue-42-cloud-turn-owner` (the unmerged threads
client that talks to the live thread routes). This branch adds:

- `internal/threads/share.go` — client and recorder calls for share/revoke
- `internal/workspace/app_workspace_share.go` — workspace capability
- `internal/ui/model/share.go` — `/share [view|comment|prompt|off]`
- `internal/ui/model/ui.go` — wires `/share` and its status line

Usage in the TUI:

```
/share                   # view link
/share view|comment|prompt
/share off
```

## Proof

- `live_proof.py` ran against `https://api.genlabs.dev` with the account
  key. It created a thread, appended a message holding fake credentials,
  shared it, read the public JSON and HTML without a credential, checked
  redaction, posted a comment as Sam, a prompt as Alex, confirmed sequence
  1→2→3, revoked, and confirmed the old link is 404. Output: `live.json`,
  `live-public.json`, `live.html`.
- `frames/tui-share-comment-140.png` and `frames/tui-share-off-140.png`
  are real `UI.View()` captures at 140x45, rendered by `render_tui.py`.
  The link shown in the first frame is the one created in `live.json`
  (revoked at the end of the run).

## Tests

- `genlabsapi`: `python -m pytest tests/test_thread_routes.py -q` — 94 passed.
- `star`: `go build ./...`, `go test ./internal/threads -count=1`,
  `go test ./internal/ui/model -run 'TestShare' -count=1`.

## Not in this slice

- Multiplayer live sync and running an agent turn from a prompt event are
  not built; a prompt link role records an attributed prompt event in the
  thread.
- Star Desktop and the web client do not show `/share` or the shared view
  yet. They need the same client calls and a shared-thread screen.

## TUI live proof from the real binary

`tui_live_proof.py` drives the rebuilt `star-bin` in a 140x45 PTY with a real
Deca model. It runs one local turn, types `/share comment`, reads the link
from the account API, opens the public link with no credential (HTTP 200, the
turn is in the body), types `/share off`, and confirms the old link returns
404. Output: `tui-live.txt`, `tui-live.json`, and `frames/tui-live-*.json`.

Run:

```
go build -o bin/star-share ./main.go
python3 artifacts/thread-share-proof/tui_live_proof.py bin/star-share
```
