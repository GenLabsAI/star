# Star TUI handoff proof

Real Star TUI sessions, driven with keystrokes in a real pty, recorded from the
actual terminal byte stream. No mocks, no scripted UI states.

- Branch: `feat/handoff-tui-proof` (based on `feat/handoff-slice4`)
- Binary: `bin/star-core`, built from this branch at commit `22f9967f6`
- Model: **Deca 2.6 mini** (`deca-2.6-mini` only) via the Deca API
- Cloud backend: the real `GenLabsAI/opencode-action-harness` workflow and the
  real handoff git branches on `GenLabsAI/star`

## What is real

- The process under capture is the real Go Bubble Tea TUI (`star-core`), not a
  fixture. It owns the pty; the recorder only writes key bytes and window
  sizes.
- "Hand Off to Cloud", "Reclaim Working Tree" and "Bring Back to Laptop" are
  selected through the palette with real `Ctrl+P` and typed text.
- The publish goes to the real cloud: real handoff id, real branch push, real
  cloud session and real `git`/files on the runner.
- The cloud turn is a real model turn on that runner. It runs the shell command
  in the prompt and its tool rows and streaming text are the product's own.
- The capture is the pty's raw output, written as an asciicast v2
  (`capture.cast`) as it arrives. The video replays that stream through pyte at
  30 fps; nothing is drawn or re-enacted.

## What was changed in the demo checkout (and why)

`tui-laptop/` is a clean clone of this branch plus three intentional local
changes, so the recording shows a real dirty laptop tree:

| Path | State | Why |
| --- | --- | --- |
| `README.md` | modified, one line appended | a real tracked edit to carry |
| `laptop-note.txt` | untracked | a real untracked file to carry |
| `.agents/setup` | untracked, executable | a documented product hook; replaces the generated dependency setup on the runner |

`.agents/setup` contains only `exit 0`. Without it the runner generates
`go mod download` as setup and the first cloud turn takes about twelve
minutes; with it the turn is minutes, which keeps the recording watchable. It
does not touch the repo, the handoff bundle or the return.

The recorder runs with a private `HOME` per capture, but the session database
lives in the checkout (`tui-laptop/.crush/crush.db`). Deleting that directory
starts a fresh Star session; the handoff branch for an identical tree is still
reused by design.

## Files

```
main/
  handoff-main.mp4      42 s, 140x45, the fast pass
  handoff-main.gif      1.4 MB version of the same
  capture.cast          raw asciicast v2 (165 KB of real pty bytes)
  timeline.json         input keys and labelled frames with timestamps
  stills/               one annotated PNG per label
  frames/               the same frames as plain text
roundtrip/
  handoff-roundtrip.mp4 149 s real-time cut, t=95 s to t=245 s
  capture.cast          raw asciicast streamed during the whole session
  capture-story.cast    the same stream trimmed to the cut
  check-5.png ...       frames from the cut (publish, busy, wake, wait)
  timeline.json         all inputs and labelled frames for the session
  frames/               every sampled frame as text, timestamps included
```

Reproduce:

```sh
# build the core
go build -o bin/star-core .

# fast pass: publish, reclaim, refused bring-back, size checks
python3 artifacts/handoff-proof/tui/record_tui.py \
  --binary bin/star-core --workdir tui-laptop --run main \
  --out artifacts/handoff-proof/tui/main

# long pass: publish, a real cloud turn, then bring back
python3 artifacts/handoff-proof/tui/record_tui.py \
  --binary bin/star-core --workdir tui-laptop --run roundtrip \
  --out artifacts/handoff-proof/tui/roundtrip

# replay the stream to video
python3 artifacts/handoff-proof/tui/render_cast.py \
  artifacts/handoff-proof/tui/main/capture.cast \
  artifacts/handoff-proof/tui/main/timeline.json \
  --out artifacts/handoff-proof/tui/main/handoff-main.mp4 \
  --gif artifacts/handoff-proof/tui/main/handoff-main.gif \
  --stills artifacts/handoff-proof/tui/main/stills
```

The Deca variables (`DECA_API_KEY`, `DECA_MODEL`, `DECA_MODEL_BASE_URL`,
`DECA_MODEL_API_KEY`) come from `.env.local` and are exported to the child
only; none are written into the repo.

## What `main` shows

42 s at 140x45, from `frames/` and `stills/`:

1. `01-startup` local session, no place badge.
2. `02-palette-open` Ctrl+P palette.
3. `03-palette-handoff-cloud` filtered on "handoff".
4. `04-after-handoff-cloud` Enter on "Hand Off to Cloud".
5. `05-cloud-published` the real toast: `Working tree published: 2054 tracked,
   2 untracked, 0 deleted (handoff ho_6aeb0e6f)` with `CLOUD` still on the row.
6. `06-cloud-badge` after the toast clears, CLOUD badge in the status row.
7. `07`–`10` reclaim through the same palette; `LOCAL` badge returns.
8. `11`–`14` "Bring Back to Laptop" after reclaim is refused:
   `ERROR This session's working tree is already on this machine`.
9. `15`–`23` window sizes: 100x24, 80x20, 64x40, with the palette open in
   each; `24` back at 140x45.

Real handoff: `ho_6aeb0e6fedbc704e3063b2081b7bdbec` (2054 tracked, 2 untracked,
0 deleted). The cloud branch was pushed; the badge is the product's own state
after the publish, not a text overlay.

## What `roundtrip` shows

One continuous real session, started at 05:18:16 UTC: publish, a real cloud
turn, then the return attempt. It is **not** a successful round trip; see
"What could not be recorded".

- Publish: `ho_6cb4f6708` (2054 tracked, 2 untracked, CLOUD badge).
- Prompt: `Run sleep 20; git status --porcelain=v1 | head -5, then reply
  exactly DONE.` The runner's setup, resume check and tool rows are visible
  with the CLOUD badge while the turn runs, at 140x45 and again at 100x24
  (`09`, `10`). The turn ended with `DONE` and the model's summary in 1m3s.
- Bring Back while the turn was still streaming is refused with
  `A cloud turn is already running; let it finish, then bring the tree back`
  (`25`–`26`). The retry after the input row says `Ready!` is accepted and
  shows `Bringing this session's working tree back from the cloud…` with the
  CLOUD badge.
- **The wake turn ran in a different, clean checkout.** The wake prompt (the
  product's own `Hand this session's working tree back to the laptop. Reply
  with OK; do not change any files.`) produced a second cloud turn whose
  output is on screen at 01:03 in the video: `[orb] resume check ok`, one
  command, one tool failure, then `OK` and the model's words:
  `The session's working tree in /tmp/agent-workspace/star (branch
  feat/handoff-tui-proof, commit 22f9967) is clean — git status --porcelain=v1
  reports no staged, unstaged, or untracked changes. I did not modify any
  files.` The handoff tree had 2054 tracked and 2 untracked changes; this one
  had none, so there was nothing for the return hook to export.
- No `refs/heads/star/return/ho_6cb4f6708` branch was ever published:
  `git ls-remote origin 'refs/heads/star/return/*'` lists only three older
  returns, none for this handoff. The two wake sessions' GitHub jobs
  (`47753689782`, `47755335888`) were created at 05:05 and 05:18 and produced
  no snapshot. The UI stayed on the "Bringing…" toast with no error until the
  host restarted at 05:44 and killed the recorder; the streamed cast has
  everything up to there.
- The handoff id is the same as the earlier (04:49) session's: Star reuses the
  published branch for an identical worktree. That earlier session's cloud
  runner was orphaned when the host restarted at 04:47.

This is the state the product left the user in, recorded rather than cleaned
up. The missing return is a bug, not a recording failure.

## Bugs found by the click-through

### Fixed

1. **The handoff toast hid the place badge.** The message row replaced the
   status/help row, so CLOUD/LOCAL disappeared for the five seconds the toast
   was up — exactly when the user checks where the tree is.
   `internal/ui/model/status.go` now reserves the right edge for the badge and
   the message row keeps it. Pinned by
   `TestStatusMessageKeepsPlaceBadgeVisible`.

2. **The confirmation clipped its own counts.** With the status row's real
   width (107 columns at a 140-column terminal while the sidebar is open) the
   full handoff id pushed `untracked/deleted` off the row. The toast now leads
   with the counts and uses `shortHandoffID`; the badge and all three counts
   fit at 140x45. `internal/ui/model/cloud.go` and `ui.go`.

### Found, not fixed

3. **The palette covers the status row on short terminals.** At 100x24 and
   80x20 the palette's box sits over the row and its background does not clear
   the whole width, so chat text shows through beside the modal. At 64x40 the
   palette fits inside the width but the status row is still under it. The
   palette is usable; it just violates the "status bar stays readable" rule.
   Frames `15`–`23` in `main`.

4. **Bring Back wakes a fresh, clean workspace, then hangs forever.** After
   the cloud turn, the accepted wake starts a new turn in
   `/tmp/agent-workspace/star` at the branch commit with a clean `git status`,
   not in the checkout that holds the published handoff tree (2054 tracked, 2
   untracked). It therefore exports nothing, and no `star/return/<id>` branch
   appears. The UI shows `Bringing this session's working tree back from the
   cloud…` with no error, progress or timeout; two wakes and more than twenty
   minutes produced no snapshot. This is the biggest gap the run exposed.

5. **A repeated publish reuses a handoff whose cloud runner may be gone.**
   Re-running "Hand Off to Cloud" from the same dirty tree reuses the existing
   handoff id (`ho_6cb4f6708` here) instead of creating a fresh one, so the
   return wake can target a session from an earlier launch. Deleting
   `.crush/crush.db` starts a new Star session but does not change this, since
   the tree is identical.

## What could not be recorded

- **A successful Bring Back in this session.** The return snapshot was never
  published (bug 4). The earlier real return in this branch's history
  (`ho_2305d00f798146b010e088e7dde6175a`: 2053 tracked, 41 untracked, applied
  directly) happened before this capture and has no video; it is not claimed
  as part of this proof.
- **The Rust launcher and its splash.** `cargo` is not available on this host,
  so the recordings start at `bin/star-core`, the Go program the launcher
  execs. The launcher's splash and file handshake are not exercised here.
- **Lease expiry and the second-handoff refusal.** Both need a clock the
  recording does not have; only the reclaim refusal is shown.
- **The upload/download of the return bundle.** There was no bundle to apply.

The TUI was driven by keystrokes and the video is its own output; no UI state
was synthesized for the video. Where a frame is a still of a long wait, the
timeline's `t` is the real elapsed time from the start of the session.
