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

## Downloads (28 December 2026, v0.1.255)

Files live in `artifacts/star-web-fixes/downloads/` in this workspace. They are not committed because several desktop files are larger than GitHub's 100 MB commit limit; upload them as release assets when the release is allowed. `checksums.txt` lists every file below except itself.

### Star CLI and TUI

| File | Size (bytes) | SHA-256 | Platform / arch | Use | Reports |
| --- | ---: | --- | --- | --- | --- |
| `star-linux-amd64.tar.gz` | 34869742 | `e76b83d9558356865bec9c2eff4b185f34cc2545385d9fc099c5f15f04ea98a6` | Linux x86_64 | Extract, copy `star` and `star-core` to `~/bin` (or run `install.sh`), run `star` | `star version v0.1.255` |
| `star-linux-arm64.tar.gz` | 31908764 | `a4c819e37c4f4250cb9971994d14ce34b82e6e4ade507752b44270e4f3f7c1da` | Linux aarch64 | Same as Linux amd64 | `star version v0.1.255` (core checked under qemu) |
| `star-darwin-amd64.tar.gz` | 36400131 | `e7d486bb26045d81b8944f5a36cfe68166dc58f0447eaf587e6bc29d6ad170c4` | macOS Intel | Extract, copy to `~/bin`, run `star`; unsigned, allow in Privacy & Security if blocked | `star version v0.1.255` |
| `star-darwin-arm64.tar.gz` | 33399678 | `277d3a0f31186b8ae5ef4bb62de883994ea360eedb611feafa5c594c711d4294` | macOS Apple Silicon | Same as macOS Intel | `star version v0.1.255` |
| `star-windows-amd64.zip` | 35318652 | `9a6ce7e8c9e691bf728c4ceda65940b3e5cd25d0fff9cfcd68612fd1125c5df1` | Windows x64 | Unzip `star.exe` and `star-core.exe` to `%USERPROFILE%\bin`, or run `star-install.ps1` | `star version v0.1.255` |
| `star-linux-amd64.bin` | 1748576 | `5aa1a21c91e486c94a5a1e5272e3be99b708398a98ccc3d084b366aa39820ff7` | Linux x86_64 | Launcher only; replaces an installed `star` | v0.1.255 |
| `star-linux-arm64.bin` | 1523136 | `798dc5747be8ec7a5ed5e7312e4bac4a03f72ad66b961fcbe79c0388db3abecf` | Linux aarch64 | Launcher only | v0.1.255 |
| `star-darwin-amd64.bin` | 1544320 | `aed2f716020909b953a162abf371399063fb1dc68dbbe41d9356048191cfca7a` | macOS Intel | Launcher only, ad-hoc signed | v0.1.255 |
| `star-darwin-arm64.bin` | 1331536 | `1f1cec6c9255c2ace8efa2d47d71cc4710f7d94245b949a49532431df13bf9b8` | macOS Apple Silicon | Launcher only, ad-hoc signed | v0.1.255 |
| `star-windows-amd64.exe` | 1618432 | `5806591ff4e2edc37cfa782368ef84ca257081699102b553aada259ea82c9de6` | Windows x64 | Launcher only | v0.1.255 |

### Star Desktop (Linux x64)

| File | Size (bytes) | SHA-256 | Use | Reports |
| --- | ---: | --- | --- | --- |
| `Star-Desktop-x86_64.AppImage` | 185094749 | `b0e37d3706327dd09656a1800191c134ebc925d7dff95409e9ef51b2839fd529` | `chmod +x` and run; no install | app `0.1.255` |
| `Star-Desktop-0.1.255-amd64.deb` | 149985452 | `adea6e28b76dbacd1ad5d23ec3ddb7b3a7e33204bd02f24d051c9fe2cc8e47e9` | `sudo apt install ./Star-Desktop-0.1.255-amd64.deb` | app `0.1.255`, package `star-desktop 0.1.255` |
| `Star-Desktop-0.1.255-x86_64.rpm` | 128502861 | `dc78b85c43a3f9c84320e74fc1cacbda973bae768a1bb6b0e0aef4b2adb6bcf9` | `sudo dnf install ./Star-Desktop-0.1.255-x86_64.rpm` (or `rpm -i`) | app `0.1.255`, package `star-desktop 0.1.255` |
| `Star-Desktop-0.1.255-x64.tar.gz` | 179952770 | `5452a8b5e06106d956248b52272400a13b1ae7a284fe83ec6481577164b3748f` | Extract and run `Star-Desktop-0.1.255-x64/Star Desktop` | app `0.1.255` |
| `latest-linux.yml` | 703 | `e8a70aae43fdca343c706640b7b5737257a88186cfa2bc1311b341105c6bb127` | Update manifest for the Linux app, not run by hand | lists `0.1.255` |

The bundled `stard` CLI reports `0.20.2` (its own upstream package version); the Electron app reports `0.1.255`. macOS and Windows Star Desktop installers were not built here: they need a Mac (dmg/actool) and a Windows machine (NSIS, or wine). The release workflow builds both.

### What was verified here

- `star-linux-amd64.tar.gz` unpacked in a clean temp directory: `star --version` and `star-core --version` both printed `star version v0.1.255`; `star --help` printed the TUI help.
- `star-linux-arm64.tar.gz`: `star-core --version` printed `star version v0.1.255` under `qemu-aarch64-static`; the arm64 launcher could not spawn the core under qemu because binfmt is not enabled here.
- Star Desktop Linux: the `.deb` extracted in a clean temp directory, the `.AppImage` extracted with `--appimage-extract`, and the `linux-unpacked` tree each started under Xvfb for 8 seconds and logged `[desktop] app startup { version: '0.1.255', platform: 'linux', arch: 'x64', isPackaged: true }`.
- `rpm -qp` reported `NAME=star-desktop VERSION=0.1.255 ARCH=x86_64`.
- `install.sh` ran against the current public `v0.1.254` release and installed `star` and `star-core` into a temp HOME; `star --version` printed `star version v0.1.254`.
- `sh scripts/check_merge_mac_manifests.sh` passed: the branch already merges `latest-mac-arm64.yml` and `latest-mac-x64.yml` into one `latest-mac.yml` (commit `ab39aa875`), so the two macOS build jobs do not collide.
- macOS and Windows CLI archives and the macOS/Windows launchers were cross-built, but could not be run here. They need a Mac and a Windows machine for a smoke test.

### install.sh note

`install.sh` is at the repository root. It detects Linux and macOS architectures, resolves the latest GitHub release (or `--tag`), verifies the archive against `checksums.txt`, and installs `star` and `star-core` into `~/bin` with the core in `~/bin/versions/<tag>/star-core`. README and `docs/01-installation.md` now point to it.
