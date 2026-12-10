# Cloud terminal proof (star#54) — REAL CLOUD RUN

This set is a **real cloud run**, not a local runner. The TUI is the real
`star-core` built from `feat/issue-54-cloud-terminal`. The API is
`https://api.genlabs.dev`, running GenlabsAPI `main` at `efe67e5`. The
machine is a GitHub Actions runner that the API started for this run, and
every frame is a screen the real TUI drew from bytes that came back over
the relay from that machine.

The older frames in `../` stay as they are: they are a **local runner**
proof and their captions say so. Nothing here replaces them.

## What the frames show

Each PNG is 1700x1000: a caption bar, then the full Bubble Tea TUI
emulated with pyte from what the real binary wrote to a 200x54 PTY. The
session id used for the login is never printed, logged or drawn.

| Frame | What it shows |
| --- | --- |
| `01-tui-ready` | The TUI before anything opens. |
| `02-cloud-mode` | `/cloud`: cloud mode on, the `CLOUD` badge in the status bar. |
| `03-opened` | The terminal open on the run: `CLOUD` badge, `Terminal on WORK`, the run id, and the shell's own prompt `runner@runnervm5g69j:~$`. |
| `04-pwd` | Typed `pwd`: the shell answers `/home/runner`, the runner's home. |
| `05-workdir` | Typed `ls -d /agent/workspace; ls -d ~/work`: `/agent/workspace` does not exist on this runner; `~/work` does. |
| `06-ls` | Typed `ls`: `actions-runner harness work` on the runner. |
| `07-machine` | Typed `uname -srm; hostname`: `Linux 7.0.0-1020-azure x86_64`, `runnervm5g69j`. This is the cloud machine, not the laptop. |
| `08-resized` | The pane is resized to 150x40 and typed `stty size` in the cloud shell reports `37 150`, so the new size reached the PTY. |
| `09-closed` | `ctrl+]` closes the viewer; the chat is back with cloud mode still on. |

Every PNG has a `.txt` twin with the same screen as plain text.

## The working directory

The API starts the shell in `DEFAULT_WORKDIR = /agent/workspace` and the
command it runs is:

```
export DECA_RUN_WORKDIR=/agent/workspace; stty cols 120 rows 32; \
  cd "$DECA_RUN_WORKDIR" 2>/dev/null || cd /agent/workspace 2>/dev/null || true; exec bash -l
```

On this runner `/agent/workspace` was **not present**, so the `cd` failed,
the fallback ran, and `bash -l` started in `/home/runner`. Frame `05`
shows that plainly. The run record in this proof was made by the terminal
action itself, so no agent job had restored a snapshot into
`/agent/workspace`. A run that a real agent job owns would have that tree;
this frame set does not claim it.

## The trail on the run

The API records opens and closes on the run. Read back after the run:

```
GET /deca/v1/runs/2d311029-75db-44d0-af3e-5e2036dcae6f/terminals  -> 200
  session c69be365-220f-4da3-a70c-e4db2af2925a  opened 22:43:28  closed 22:44:29  reason 'closed'
  session dc86e4d2-9626-44b2-ad50-375c1b992e45  opened 22:43:18  closed 22:45:38  reason 'closed'
```

The first session is the one the drawn frames come from, closed by the
TUI's `ctrl+]`. The second is the driver's own fault, not the TUI's: it
pressed the direct key, that open did not attach a viewer inside the
driver's wait, the driver then took the palette path, and that path
opened the session the frames show. The driver closed the stray one with
`DELETE`, which answered `200`.

## Status codes seen live

| Call | Without login | Signed in |
| --- | --- | --- |
| `GET /deca/v1/runs/<run_id>/terminals` | `401 {"error":"Unauthorized"}` | `200 {"terminals":[...]}`, `404 {"error":"not found"}` for a run you do not own |
| `POST /deca/v1/runs/<run_id>/terminal` | `401 {"error":"Unauthorized"}` | `200` with `session_id`, `relay_url`, `terminal_token`, `workdir`, `command` |
| `DELETE /deca/v1/runs/<run_id>/terminal/<session>` | `401` | `200 {"status":"closed"}`, and a second close is a no-op |

The relay socket refuses the viewer without the per-session token
(`deca_term_...`), so the session id alone is not a capability.

`DecaRunTerminals` is created by `init_thread_tables()` when the app
boots, so no separate migration step was needed; the first trail read
returned `200 {"terminals": []}` on the new table.

## Files

- `drive_cloud_terminal.py` — boots the real `star-core` in a PTY, turns
  cloud mode on, opens the terminal, types, resizes and captures pyte
  screens to `frames/`. It reads the login from `DECA_SESSION_ID` only.
- `check_cloud_routes.py` — the route and trail check with and without a
  login. `--read-only` skips the open.
- `check_cloud_transport.py` — opens a terminal, attaches the viewer,
  types, resizes, drops, reconnects and reads the buffered output, then
  closes and reads the trail.
- `trail.py` — prints the terminal trail of one run.
- `capture-notes.txt` — the frame list from the run that made them.
- `frames/` — the captured cells, the input to the PNGs.

Run it again like this (the value stays in the environment):

```
DECA_SESSION_ID=... /tmp/venv/bin/python drive_cloud_terminal.py \
  --binary ../../../bin/star-core --out-dir .
/tmp/venv/bin/python ../render_frames.py --frames-dir frames --out-dir . \
  --badge " CLOUD RUN " --label "REAL CLOUD RUN - api.genlabs.dev"
```

`../render_frames.py` paints frames only; it never invents text. Its
default label still says local runner proof, so the local set keeps its
honest caption.
