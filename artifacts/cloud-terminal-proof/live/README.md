# Cloud terminal live API proof (star#54)

Proof run against the real deployed API `https://api.genlabs.dev` on
2026-12-15. Auth was `DECA_API_KEY` from the environment (a test token;
value never logged). The account shown by the API trail is the managed
test account `opencode@genlabs-managed-account.com`.

No product code changed. The bridge proof uses `bin/star-core` built
from the workspace branch at `98d7f0acb`, which includes the merged
`84f9a388d` cloud terminal work. The TUI key test uses `star-core` built
from `origin/proof/issue-54-cloud-terminal` at `9769fac5e`.

## Merged `star cloud-terminal` bridge

`drive_bridge_terminal.py` runs the real `star-core cloud-terminal`
binary in a PTY, waits for the shell, types commands, resizes the pane,
and captures pyte screens as 1700x1000 frames.

Run id: `1892729c-c69b-4782-a607-75e9849ac9fb`

| Frame | What it shows |
| --- | --- |
| `01-opened.png` | The bridge opened a shell on the cloud run. |
| `02-identity.png` | `hostname` -> `runnervm5g69j`, `pwd` -> `/home/runner`, `uname -srm` -> `Linux 7.0.0-1020-azure x86_64`. |
| `03-marker.png` | `echo LIVE-54-OK` answered `LIVE-54-OK`. |
| `04-running.png` | `sleep 6; ...` is still running; the shell prompt has not returned. |
| `05-survived.png` | After 6 seconds the shell returned `STILL-ALIVE-6S`. |
| `06-resized.png` | Pane resized to 150x40; `stty size` in the cloud shell reports `40 150`. |
| `07-closed.png` | `exit` logged out of the cloud shell. |

The trail recorded the session open and close (`close_reason: closed`,
`closed_at: 2026-12-15T16:02:45Z`). See `capture-notes.txt`.

## Transport and disconnect survival

`check_live_transport.py` opens a terminal on a fresh run through
`api.genlabs.dev`, attaches the viewer with the scoped token, runs
commands, resizes, drops the viewer during a 5 second command, reconnects
and reads the buffered output, then closes and reads the trail. Output is
in `transport.log`.

- `POST /deca/v1/threads` -> 201; `POST .../runs` -> 201.
- `POST /deca/v1/runs/<id>/terminal` -> 200; relay host `api.genlabs.dev`.
- Shell prompt in 56.7s.
- `hostname`, `pwd`, `uname -srm` gave `runnervm5g69j`, `/home/runner`,
  `Linux 7.0.0-1020-azure x86_64`.
- Resize to 150x40: `stty size` gave `40 150`.
- Viewer dropped during `sleep 5; echo AFTER-DROP-5S`; reconnect replay
  saw `AFTER-DROP-5S`, and the same shell answered `RECONNECT-42`.
- Trail 200 before close; `DELETE .../terminal/<session>` 200; trail after
  close shows `close_reason: closed`.

## TUI `ctrl+shift+t` test

`drive_tui_keys.py` runs the proof-branch TUI in a 200x54 PTY against the
real API. It turns cloud mode on, closes the slash palette, sends
`ctrl+shift+t` as the CSI-u sequence `ESC[84;6u`, captures the screen,
then opens the terminal through the command palette (`ctrl+p`, `terminal`,
enter), types commands, and closes with `ctrl+]`.

Result: **`ctrl+shift+t` did not open the cloud terminal.** Frames `02` and
`03` show the chat with the `CLOUD` badge and the palette closed, before
and after the key. The palette path opened the same terminal and returned
`TUI-54-OK` (frames `05`-`07`). The proof branch keymap binds the cloud
terminal to `alt+t`, not `ctrl+shift+t`; no fix was made in this job.

| Frame | What it shows |
| --- | --- |
| `01-tui-ready.png` | Real TUI ready on the proof branch. |
| `02-cloud-mode.png` | Cloud mode on; `CLOUD` badge in the status bar; palette closed. |
| `03-after-ctrl-shift-t.png` | Sent `ctrl+shift+t`; screen unchanged, terminal did not open. |
| `04-palette-sent.png` | Sent palette command `terminal` + enter. |
| `05-opened.png` | Terminal opened through the palette; cloud shell prompt. |
| `06-commands.png` | `hostname`, `pwd`, `uname -srm` answered for the runner. |
| `07-marker.png` | `echo TUI-54-OK` returned `TUI-54-OK`. |
| `08-closed.png` | Closed with `ctrl+]`; back to chat. |

## Notes and limits

- The shell starts in `/home/runner`, not `/agent/workspace`, on a
  terminal-only run; the same as the earlier proof.
- The Every MCP `dejargonify` skill could not be run: this environment
  has no Every MCP connection or credential. The issue comment was
  written in plain English directly.
- The bridge/TUI runs and the transport run all answered from a
  GitHub Actions runner (`runnervm5g69j`, Linux 7.0.0-1020-azure x86_64).
