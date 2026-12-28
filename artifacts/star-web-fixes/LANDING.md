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
