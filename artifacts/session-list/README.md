# Session list: local + cloud + team threads

This folder holds the proof for the merged TUI session list (`ctrl+s`) on
branch `freebuff/6293575c6cad4e85b4b216a9`, off `main` at `f1d8554e5`.

## What the list shows

- Signed out: local sessions only, exactly as before, each marked
  `[this device]`.
- Signed in: one list with the local sessions, the account's cloud threads
  and the team threads the account may see. Each row is marked
  `[this device]`, `[cloud]`, or `[team <name>]`.
- A local session already bound to an account thread is shown once, with the
  location of that thread.
- A cloud/team thread with no local copy is read from the account when
  selected and opens in the normal chat view. Local-only rows keep their
  local-only actions; remote rows cannot be renamed or deleted locally.

No server code in GenlabsAPI was changed. No commands were re-added; the
hidden command entries from `fix/tui-commands-launch` are untouched.
Watchtower is untouched.

## Proof

- Build/vet/tests: see `checks.txt` in the worktree report.
- Live API (`https://api.genlabs.dev`), signed in with the test account
  (`TEST_SESSION_ID` + `DECA_API_KEY`):
  - `live-01-merged-list.png` / `.txt`: 10 local threads marked
    `[this device]` and 4 live cloud threads marked `[cloud]` in one list.
  - `live-02-cloud-open.png` / `.txt`: selecting `[cloud] Pass 5 star clone
    freq 1` opens it in the normal chat view with its live transcript
    ("Cloud setup done.") and the `CLOUD` footer.
- Team half on a local stub (`serve_stub.py`), because `GET /deca/v1/teams`
  for the live test account returns `{"teams":[]}`:
  - `stub-01-merged-list.png` / `.txt`: local rows, `[cloud] Cloud from
    stub`, `[team Alpha] Team cloud plan`, `[team Alpha] Team local run`
    and `[team Alpha] Private team note` in one list. The stub's account
    local thread is not listed.
  - `stub-02-team-cloud-open.png` / `.txt`: `[team Alpha] Team cloud plan`
    opens in the normal chat view with its transcript and
    `Alpha · member · team-public`.
  - `stub-03-team-local-open.png` / `.txt`: `[team Alpha] Team local run`
    opens in the same view; the stub returns read-only access and the chat
    says `You can only read this team thread.`
  - The stub has no live hub stream, so the chat shows the stub's 404 line
    for the stream while the transcript itself is imported from the thread
    snapshot.

## Reproduce

```sh
# Live
/tmp/venv/bin/python artifacts/session-list/drive_live.py \
  bin/star .tmp/session-list-proof/project .tmp/session-list-proof/home artifacts/session-list

# Stub team half
/tmp/venv/bin/python artifacts/session-list/serve_stub.py 8877 &
/tmp/venv/bin/python artifacts/session-list/drive_stub.py \
  bin/star .tmp/session-list-proof/stub-project .tmp/session-list-proof/stub-home artifacts/session-list

# Stills
/tmp/venv/bin/python artifacts/session-list/render_screens.py \
  .tmp/session-list-proof/home/live.cast .tmp/session-list-proof/stub-home/stub.cast artifacts/session-list
```

The live scripts use the real `star` binary built from this branch. The
project stores are seeded through `tools/searchproof`; the model provider in
`crush.json` is a local mock and is not called by the session list.
