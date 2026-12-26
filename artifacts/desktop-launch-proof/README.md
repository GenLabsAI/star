# Star Desktop live launch proof (26 Dec 2026)

This is a real launch of the **packaged Linux Star Desktop** on this machine,
signed in with the test account's live session against `https://api.genlabs.dev`.
No stand-in API, no fixture data, no live data was written or deleted.

- Branch: `fix/desktop-patch-proof` (not `main`)
- Paseo base: tag `v0.20.2`, commit `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`
- Applied patch series: `0001` through `0026` (all 26 applied to a fresh clone;
  see `patch-apply.txt`)
- Built binary: `packages/desktop/release/linux-unpacked/Star Desktop`
- Screenshots: `01-teams-list.png`, `02-team-thread.png`,
  `02b-local-row.png`, `03-local-run-readonly.png`
- Raw run log: `capture.txt`, `app-stdout.txt`, `app-stderr.txt`
- Build log: `build.txt` (all steps exit 0)

## What each desktop step showed

The script started the packaged app with a fresh `PASEO_HOME`, the bundled
daemon, `DECA_AGENT_API_BASE_URL=https://api.genlabs.dev`, and a fresh session id
from `POST https://api.genlabs.dev/login` in `DECA_SESSION_ID`. The session id
was passed through the environment only; no credential or session token is in
this folder or in the commit.

| Step | What was seen |
| --- | --- |
| Build | `build:app-deps`, `build:server`, Expo web export, precompress, desktop main and `electron-builder --linux dir --x64` all exited 0. Electron 44.2.0 packaged the app; no `electron-builder.yml` or launcher workaround was needed. |
| Launch | `Star Desktop` opened on Xvfb `:199` (Ubuntu 24.04 libraries extracted under `.desktop-build/sysroot`, because this box has no root or display libraries). Playwright connected over CDP (`Chrome/152.0.7977.76`). The first screen was `star://app/open-project` with the Star sidebar (`New workspace`, `History`, `Search`, `Schedules`, `Teams`, `Watchtower`). |
| Sign in with existing session | No sign-in form appeared; the existing session was accepted. Clicking `Teams` loaded the live account with no `teams-error`: 52 account threads in `Your threads`, `Shared with you` and `Team threads`, plus team `Star Live Test 105` (role `member`). See `01-teams-list.png`. |
| Open a team thread | Opened **Team live test thread** `ec852140-9120-4abe-a59f-e978c52a21c4` at `star://app/teams/thread/dafee2f1-f982-4cca-9e78-a2d8588ab0d8/ec852140-9120-4abe-a59f-e978c52a21c4`. Loaded view showed title `Team live test thread`, identity `Star Live Test 105 [team-public] Your role: member`, text `No messages in this team thread yet.`, and the prompt composer. See `02-team-thread.png`. |
| Open a local run started elsewhere | Back on Teams, opened local thread `c56bec54-6227-4cec-bd12-587ad43e53c5` at `star://app/teams/thread/yours/c56bec54-6227-4cec-bd12-587ad43e53c5`. The read-only box was visible with `This run is local and was started on another device. You can read it here, but only the device that started it can prompt, answer, or stop it.` The header showed `Star Live Test 105 [team-public] Your role: owner`; history showed `Member: Reply with READY and stop.` and `Assistant: Local mock reply READY.` Prompt input count was 0, read-only composer was present, and its `Send` button was disabled. See `03-local-run-readonly.png`. |
| Quit | Closed the window; the app process exited with code 0 and signal null (`QUIT_MODE window-close`, `QUIT_EXITED true`, `QUIT_EXIT_CODE 0`). The bundled `stard daemon` from the temporary proof home stayed behind and was stopped by us during cleanup. |

The flow was run twice. On the first run the team-thread screenshot was taken
while the live thread request was still loading (backend responses took about
4.6 s, visible in the daemon log); the second run waited for the identity line
and produced the loaded team-thread screenshot above. Both runs showed the
local read-only line with the same result.

## Patch series and Go checks

- The five fix branches (`fix/issue-52-local-run-readonly`,
  `fix/transient-5xx-retry`, `fix/issue-105-teams-web-only`,
  `fix/login-cloud-message`, `fix/cloud-dead-run`) and the desktop patch branch
  already contain `main` at `e2229e77a511201b4155a32bd357ec4374f6da56`, the same
  commit as `origin/main` from `git ls-remote`; no rebase was needed and no
  conflicts occurred. Local `main` was not moved.
- Patch context edits on this branch: `0022` two context lines
  (`|| "[team-public]"` and `.trimStart()`); `0024` stale `StarTeamsRequest`
  union context and `normalizePermissions` hunk position; new
  `0026-star-local-run-readonly.patch` adds desktop handling for local runs.
- `go build ./...` exited 0.
- `go vet ./...` first exited 1 on a pre-existing `main` issue:
  `internal/cloud/client.go:60:11: assignment copies lock value to clone:
  github.com/charmbracelet/crush/internal/cloud.Client contains sync.Mutex`.
  Fixed in `WithDeviceID` by building a new `Client` instead of copying the
  struct (this is CLI client code, not backend code); `go vet ./...` then
  exited 0 (`go-vet-after-fix.txt`).
- Tests ran one package at a time per `AGENTS.md` (not `go test ./...`):
  `internal/threads`, `internal/cloud`, `internal/ui/dialog`,
  `internal/ui/model`, `internal/workspace`, `internal/cmd` all passed; see
  `go-check.txt`. The `internal/ui/model` run refreshed tracked
  `artifacts/tui-*.txt` temp-path snapshots; those unrelated edits were
  restored before commit.
- Desktop app tests for the new patch: `npx vitest run
  src/teams/star-teams.test.ts` passed 10/10 (`vitest-star-teams.txt`).

## Not covered

- Headless Xvfb only (no GPU, no physical display).
- The test account has 0 credits, so this proof only opens and reads threads;
  no prompt was sent and no cloud turn was started.
- Linux unpacked build only; Windows/macOS installers and signing were not
  tested.
- The local run opened here is the finished run started earlier on another
  device; the read-only notice is shown for the newest run when it has
  `local: true`.
