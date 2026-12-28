# TUI wordmark + local read-only notice follow-up

Date: 2026-12-28

Branch: `fix/star-web-fixes`. Base: `5bd534064cccf7e9f7304a531f36153f25b08578`.
This worktree is on detached `HEAD` because another chat worktree has that
branch checked out; commits were pushed from detached `HEAD` to
`origin/fix/star-web-fixes` with `cloud_git`.

## 1. Landed commits

Both detached commits are on `origin/fix/star-web-fixes`:

- `ccf33e336` — `fix(watchtower): avoid nil client panic when signed out`
- `b54f945ea` — `docs(proof): add TUI and watchtower proof pass artifacts`

Verified after fetching the remote branch:

```sh
git log --oneline -4 origin/fix/star-web-fixes
# b54f945ea docs(proof): add TUI and watchtower proof pass artifacts
# ccf33e336 fix(watchtower): avoid nil client panic when signed out
# 5bd534064 fix: merge the Star Web fixes into one 34-patch series

git merge-base --is-ancestor 5bd534064cccf7e9f7304a531f36153f25b08578 origin/fix/star-web-fixes
# exit 0
git merge-base --is-ancestor ccf33e336 origin/fix/star-web-fixes
# exit 0
```

Follow-up code commit: `e979f23c9` — `fix(ui): show local read-only notice at
open and repair STAR wordmark`. This artifacts folder is added in the proof
commit on the same branch.

## 2. Local read-only notice at open

The session-list row already knows it is `[local, read-only]`
(`workspace.SessionListEntry.ReadOnly`), but the flag was dropped when the
list was mapped to dialog entries. On open the chat waited for a hub state
frame or a refused prompt, so a row whose hub state has no run showed its
transcript and prompt box with no notice.

Changes:

- `internal/ui/dialog/sessions_item.go`: `AccountThreadRef` carries `ReadOnly`.
- `internal/ui/model/sessionlist.go`: copies `entry.ReadOnly` into the ref.
- `internal/ui/model/cloud.go`: `openCloudWorkItem` and `cloudWorkOpenedMsg`
  carry the read-only flag.
- `internal/ui/model/ui.go`: selecting the row passes `acct.ReadOnly`; the
  open handler calls `markHubLocalReadOnly`; `loadSessionMsg` appends the
  notice after the transcript is installed.
- `internal/ui/model/cloudthread.go`: `markHubLocalReadOnly` records the
  existing `hubLocalReadOnlyMessage`; `hubLocalReadOnlyNotice` reuses
  `hubLocalNotice`, which adds the persistent `Local: <message>` line to the
  chat and the same info toast. The existing wording is unchanged:

  > This run is local and was started on another device. You can read it here, but only the device that started it can prompt, answer, or stop it.

- Prompt refusal still uses the same map, so the prompt box stays blocked.

Proof: the local account stub (`artifacts/session-list/serve_stub.py`), real
`bin/star-core` in tmux 120x36, stub auth only (no live API):

- `before/readonly-open.png` / `.txt`: earlier pass, same stub row opened, no
  `Local:` line (only the stub's hub 404 line).
- `after/ro-list.txt`: session list showing `[local, read-only] Local on
  another machine`.
- `after/ro-open.png` / `.txt`: opening that row now shows
  `Local: This run is local and was started on another device. You can read
  it here, b…` at the top of the chat (wrapped/truncated by the sidebar
  width), with the transcript and the stub's expected `Cloud: Cloud live
  stream stopped … (HTTP 404 …)` line below.

Tests added: `TestLocalReadOnlyRowShowsNoticeAtOpen` and
`TestSessionsPickerCarriesLocalReadOnlyFlag`.

## 3. STAR wordmark repair

Fault: this was not width fitting, row padding, rune width or colour resets.
`renderStarWordmark` was a hardcoded 3-row, 18-cell box-drawing string with
wrong glyphs:

- S row 2 was `╰──╮`, which keeps both sides connected across all three rows,
  so S rendered as a closed box/"8".
- A and R ended in `╵  ╵` / `╵ ╰╴`; the R leg used the half-stroke `╴` and the
  shapes read as tables/boxes in the header.
- Every row was already 18 cells wide and the meta row was width-fitted, so
  the slash rows were aligned; only the letter art itself was wrong.
  `TestRender` pinned the broken string.

Fix: `renderStarWordmark` now returns the STAR wordmark in the same clean
three-row block letterforms already used by the Hyperstar mark:

```
▄▀▀▀▀ ▀▀▀▀▀ ▄▀▀▀▄ █▀▀▀▄
▀▀▀▀█   █   █▀▀▀█ █▀▀▀▄
▀▀▀▀▀   ▀   ▀   ▀ ▀   ▀
```

All three rows are 23 cells, so the meta/version row, left field and right
field still align and truncate cleanly. `SmallRender` is unchanged and its
test still passes.

Proof (real `bin/star-core`, fresh HOME, tmux, `TERM=xterm-256color`,
`COLORTERM=truecolor`; PNGs rendered with
`artifacts/tui-watchtower-pass/render_ansi.py`):

- 120x36: `before/120x36.png` / `.txt` → `after/120x36.png` / `.txt`
- 60x24: `before/60x24.png` / `.txt` → `after/60x24.png` / `.txt`

`internal/ui/logo/logo_test.go` now checks all three corrected rows in the
normal, Hyper wide and Hyper compact renders, checks that the old
`╭──╮╶` art is gone, and keeps `TestSmallRender`.

Note: the Rust launcher splash has its own pinned copy of the old box-drawing
`WORDMARK` in `launcher/src/splash.rs`; it was left alone to keep this pass
scoped to the TUI.

## 4. Checks

Run from this worktree with Go 1.27.5, `CGO_ENABLED=0`,
`GOEXPERIMENT=greenteagc`:

| Check | Result |
| --- | --- |
| `go build ./...` | pass (exit 0) |
| `go vet ./...` | pass (exit 0) |
| `GOOS=windows go build ./...` | pass (exit 0) |
| `go test ./internal/ui/logo -run 'TestRender|TestSmallRender' -count=1` | pass |
| `go test ./internal/ui/model -run 'TestLocalRunReadOnly|TestLocalReadOnlyRowShowsNoticeAtOpen|TestSessionsPicker|TestTeamThreadOpensInNormalChat|TestLogoVersionTextStripsOnlyLeadingV' -count=1` | pass |
| `go test ./internal/ui/dialog -count=1` | pass |

## 5. Needed from you

- Nothing to unblock these changes.
- The local `fix/star-web-fixes` ref in this worktree still points at
  `5bd534064` because it is checked out in another chat worktree; the remote
  branch has all commits. Update that worktree with a pull/merge if you want
  the local ref moved.
- If you want the launcher splash's STAR art updated to the same block
  wordmark, that needs the splash contract re-pinned
  (`launcher/splash_contract.json`) and its Rust test updated; say so and I
  can do it as a follow-up.
