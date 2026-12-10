# Cloud terminal proof (star#54)

This directory holds two sets:

- `cloud/` — **a real cloud run**: the real TUI against
  `https://api.genlabs.dev`, typing into a shell on the GitHub Actions
  runner the API started. Every frame there says `REAL CLOUD RUN`.
- this directory and `frames/` — **a local runner proof**, made when no
  cloud run was reachable. Every frame says `LOCAL RUNNER PROOF - NOT A
  CLOUD RUN`. The rest of this file describes that local set.

## Local runner proof — not a cloud run

**This is a local proof.** The TUI, the relay protocol and the PTY are
real, but the machine is this container, not a GenLabs cloud runner. No
frame here is a cloud run. The caption bar on every PNG says
`LOCAL RUNNER PROOF - NOT A CLOUD RUN` for the same reason.

The cloud machine was not reachable from this environment: the public API
needs a signed-in session and the runner lives in a GitHub Actions job
behind the `opencode-action-harness` workflows. The transport here is the
one the cloud uses (same binary frames, same endpoints, same token
scoping), so the Star side is exercised honestly; only the host is local.

## What the frames show

Each PNG is 1700x1000: a caption bar, then the full Bubble Tea TUI
emulated from the bytes the real `star-core` binary wrote to a 200x54 PTY.
The text is not drawn by hand.

| Frame | What it shows |
| --- | --- |
| `01-tui-ready` | The full TUI at 1700x1000 before the terminal opens. |
| `02-cloud-mode` | Cloud mode on; the `CLOUD` badge is in the status bar. |
| `03-opened` | The cloud terminal opens: `CLOUD` badge, "Terminal on …", run id. |
| `04-pwd` | Typed `pwd`; the shell starts in the run's working tree. |
| `05-ls` | Typed `ls`; the real files in that tree. |
| `06-git-status` | Typed `git status --short`; a real git working tree. |
| `07-cat-readme` | Typed `cat README.md`; real file contents. |
| `08-fullscreen` | `less` runs full-screen; cursor addressing and the alternate screen work. This container has no `vim`, so `vim` itself is unproven. |
| `09-resized` | The pane is resized to 150x40 and the TUI/PTY reflow. |
| `10-closed` | The terminal is closed and the chat is back. |

Each frame has a `.txt` twin with the same screen as plain text.

## Files

- `local_run_terminal_relay.py` — a local stand-in for the API. It has
  `POST /deca/v1/runs/<run>/terminal`, `DELETE .../<session>`,
  `GET .../terminals` (the open/close trail), a browser websocket that
  enforces the per-session token, and a runner websocket. It keeps a
  bounded scrollback and does **not** close the runner when the viewer
  disconnects.
- `local_pty_runner.py` — a real PTY runner. `pty.fork`, `bash` in the
  run's workdir, `TIOCSWINSZ` on resize, `0x02` on exit.
- `drive_cloud_terminal.py` — boots the real `star-core` binary in a PTY,
  turns cloud mode on, opens the terminal (key or palette), types, resizes
  and captures pyte screens to `frames/`.
- `render_frames.py` — paints one captured screen to a 1700x1000 PNG with
  a caption bar and a CLOUD MACHINE label.
- `check_local_transport.py` — a transport-only end-to-end check: open,
  type, resize, disconnect, reconnect, close, trail.

## Protocol (same as the cloud relay)

Every websocket message is binary and starts with a type byte:

```
0x00  PTY data (both directions)
0x01  resize: !HH cols, rows
0x02  exit: one exit-code byte
0x03  ping
```

The browser sends `0x00` input and `0x01` resize. The runner sends `0x00`
output and `0x02` on exit. The viewer URL carries
`?token=<terminal_token>`; a wrong or missing token is `1008 auth_failed`.

## Run it

```sh
# 1. a real working tree for the run
mkdir -p /tmp/star-cloud-54/workspace
git -C /tmp/star-cloud-54/workspace init -q
# (drive_cloud_terminal.py creates the README and commit for you)

# 2. build Star
go build -o bin/star-core .

# 3. relay + real PTY runner + TUI frames
/tmp/venv/bin/python artifacts/cloud-terminal-proof/drive_cloud_terminal.py \
    --binary bin/star-core --out-dir artifacts/cloud-terminal-proof \
    --start-relay

# 4. PNGs
/tmp/venv/bin/python artifacts/cloud-terminal-proof/render_frames.py
```

Transport-only check (no TUI):

```sh
/tmp/venv/bin/python artifacts/cloud-terminal-proof/local_run_terminal_relay.py --port 8944 &
/tmp/venv/bin/python artifacts/cloud-terminal-proof/check_local_transport.py
```

It prints a transcript that contains `README.md`, `tracked.txt` and
`cloud terminal proof`, then `reconnect saw AFTER-RECONNECT: True`, then
the open/close trail. That is the disconnect-survival rule and the audit
trail, proven on the real protocol.

## What is still unproven

- A real cloud run: no signed-in session and no reachable runner here.
- That a fresh cloud runner restores the **same** working tree the agent
  used. The harness keys its snapshot by the terminal session id, not by
  the run or the chat, so a new terminal job can start on a fresh tree.
  The shell still starts in `/agent/workspace` when it exists, but sharing
  the agent's tree needs a harness change.
- The GitHub Actions dispatch path for the new run-terminal route.
