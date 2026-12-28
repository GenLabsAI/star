# Star Web fixes: landing note

Branch: `fix/star-web-fixes`
Merge commit: `88c2af6e995970bf1a3fe23175cc096bd8d8228f`

## What changes for a user

- Star Web lists the `Star` provider with GPT-5.2 and Gemini 3.1 Flash Lite, and can create cloud threads.
- Opening a cloud or local thread in Star Web only reads it. It does not start a run or wake one.
- A local run opened from another device shows a read-only notice and has no prompt box.
- When the account session expires (401), Star Web clears cached account state, shows the sign-in gate, and keeps the unsent draft.
- The session list shows your own threads and hides team threads by default.
- Watchtower refreshes faster: the account lists and unread count run together, and it stops retrying a non-retryable 500.
- Watchtower no longer crashes when signed out.
- The TUI shows the local read-only notice as soon as a local run is opened from another device.
- The STAR wordmark in the terminal exit banner and the launcher splash is one clean block mark, not the old garbled box drawing.

## Issues covered

- #104 Use Star in a web browser, signed in
- #48 One screen shows every agent you have running, here and in the cloud
- #52 The account owns your threads, agents and memory, local or cloud

## Checks run on the merged tree

| Check | Result |
| --- | --- |
| `go build ./...` | pass |
| `go vet ./...` | pass |
| `GOOS=windows go build ./...` | pass |
| `go test ./internal/threads ./internal/watchtower ./internal/cmd ./internal/ui/... -count=1` | one failure: `internal/ui/exitbanner` `TestRenderKeepsTheWordmarkWholeAtNarrowWidths` still expects the old garbled wordmark. All other packages pass. This test was already stale on the branch before the merge. |
| `cargo test --release` in `launcher/` | pass: 73 passed, 2 desktop e2e tests ignored |
| `go run ./tools/splashguard` | pass: `splash contract: ok` |

## Skipped

- `build:star-web` and the browser suites were skipped for disk, as planned. They need a later pass.
- Two launcher desktop e2e tests are ignored by the test suite and were not run.

## What is not proven yet

- The browser changes were not rebuilt or tested in this pass.
- The Watchtower timing numbers come from the earlier run in `artifacts/watchtower-speed/REPORT.md` and were not re-measured here.
- The Windows build was compiled, not run.
- The exit banner test still checks the old wordmark, so the test suite is red until that test is updated.

## Proof images already in the repo

- Star Web: `artifacts/star-web-fixes/01-provider-list.png`, `02-cloud-created.png`, `03-cloud-thread-open.png`, `04-local-thread-readonly.png`, `05-signed-in-cached.png`, `06-401-sign-in-gate.png`
- Watchtower: `artifacts/watchtower-speed/before/dashboard.png`, `artifacts/watchtower-speed/after/dashboard.png`, `artifacts/watchtower-speed/after/splash-settled.png`
- TUI: `artifacts/tui-wordmark-and-readonly/before/120x36.png`, `artifacts/tui-wordmark-and-readonly/after/120x36.png`, `artifacts/tui-wordmark-and-readonly/after/ro-open.png`

## Needs his decision

- The exit banner test expects the old garbled wordmark. Should we update that test to the new mark, or change the mark back?
- Should the skipped Star Web build and browser suites run in a later pass?
- The local `fix/star-web-fixes` branch in the other worktree is still at `5bd534064`. It needs a refresh from origin.

## Later pass: test fix and full checks (28 December 2026)

### Wordmark test fix

Updated `internal/ui/exitbanner` `TestRenderKeepsTheWordmarkWholeAtNarrowWidths` to pin the new 23-cell block mark. It checks all three rows, their 23-cell width, the gradient colour codes, and the no overflow rule at widths 18 to 28 where the single-line fallback is shown. It also checks the full three-row mark at width 29 (the narrowest that fits) and at width 80 (a normal width). It rejects the old box-drawing art in every case.

Command from the request: `go test ./internal/ui/exitbanner ./internal/ui/logo ./internal/ui/cmd -count=1`. This failed setup because `internal/ui/cmd` does not exist in this repo; the command package is `internal/cmd`. Ran `go test ./internal/ui/exitbanner ./internal/ui/logo ./internal/cmd -count=1` instead: all three packages passed, exit 0.

### Checks run in this pass

The Star Web checks used a fresh checkout of pinned Paseo `6d9c2f71` with all 34 patches applied and `npm ci` completed (exit 0). No live API and no real account were used.

| Check | Result |
| --- | --- |
| `go test ./internal/ui/exitbanner ./internal/ui/logo ./internal/cmd -count=1` | pass, all three packages ok, exit 0 |
| `npm run build:star-web` | pass, exit 0, 81 files, 28 MB total (28,124,932 bytes) |
| App vitest unit suite (`npm test --workspace=@getpaseo/app -- --project unit`) | fail: 5 files failed, 809 passed (814); 8 tests failed, 9230 passed (9238) |
| Server test suite (`npm test --workspace=@getpaseo/server`) | fail in unit: 9 files failed, 548 passed, 4 skipped (561); 29 tests failed, 10501 passed, 68 skipped (10598). Integration suite did not run because unit stopped the chain. |
| App browser suite (`npm run test:browser --workspace=@getpaseo/app`) | fail: 7 files and 200 tests passed; 1 file failed to import, 1 unhandled iframe error; the run stopped with 104 files total and 96 files not run |
| Star Web browser proof (`artifacts/star-web-fixes/proof.mjs`) | pass, exit 0, all three scenarios passed on the local build with local fixtures |

App unit failures:
- `src/diagnostics/app-diagnostic-report.test.ts` (1): `star://pairing-secret` is not fully redacted.
- `src/hosts/host-refusal.test.ts` (2): tests still expect the old Paseo wording; the app says Star Desktop.
- `src/i18n/resources.test.ts` (1): test expects the old terminal session wording; the app has Star wording.
- `src/styles/unistyles-module-scope.test.ts` (1): timed out at 5000 ms.
- `src/desktop/daemon/daemon-management-error.test.ts` (3): tests still expect the old Paseo wording; the app says Star Desktop.

All five focused Star Web app test files passed inside the full run: `genlabs/api.test.ts` (10), `genlabs/daemon-transport.test.ts` (12), `genlabs/star-web-ui.test.tsx` (9), `teams/star-teams.test.ts` (11), `teams/thread-seen.test.ts` (3).

Server unit failures:
- `src/services/github-service.test.ts`: many failures because `gh` is not installed in this workspace.
- `src/server/agent/providers/claude/agent.test.ts` and `agent.history-load.test.ts`: failures because no Claude Code binary is installed, so the Claude provider is not available.
- `scripts/measure-file-observer.test.ts`: failed with `EMFILE` too many open files.
- `src/server/config-relay.test.ts` (2): legacy relay-on tests do not match the relay-off default patch.
- `src/server/session/daemon/daemon-session.test.ts` (1): diagnostics redaction leaves `pairing-secret` in a `star://` link.
- `src/server/bootstrap.smoke.test.ts` (2), `src/terminal/worker-terminal-manager.test.ts` (1), and `src/server/agent/provider-options.test.ts` (1): failed in the unit run.

Star Web browser proof details:
- Provider list showed `Star` with `GPT-5.2` and `Gemini 3.1 Flash Lite`; cloud create sent `POST /deca/v1/threads` with `source: "cloud"` and no wake or prompt followed.
- Opening cloud and local threads sent reads only, zero wakes; the local run showed the read-only notice and no prompt box.
- On 401, cached account state, workspace rows and IndexedDB rows (7 to 0) were cleared, the sign-in gate showed, and the unsent draft text stayed.

### What is still unproven

- No real signed-in Star Web session against the live Genlabs API was tested. No test credential is in the workspace. The browser proof used a fixture session and a mocked API.
- The app unit suite and server unit suite are not green on the patched tree; the failures listed above remain. The server integration suite did not run because the unit suite failed first.
- The general app browser component suite did not complete. Only 7 of 104 files finished before the run stopped.
- The local `fix/star-web-fixes` branch ref in the other chat worktree is still at `5bd534064`; origin now has the test fix. That worktree belongs to another chat and was not changed here.

### Needs his decision

- Fix the failing app and server tests listed above, or decide they are out of scope for this branch. Several are stale Paseo wording tests or missing tools (`gh`, Claude Code binary), and two server failures come from the relay-off patch.
- Refresh or remove the old `fix/star-web-fixes` worktree in the other chat so the local branch points at the new origin head.
