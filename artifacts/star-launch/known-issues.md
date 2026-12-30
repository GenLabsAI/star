# Known issues

Read this before you install. These are the gaps that are real on January 1, 2026. None of them are hidden behind a "coming soon."

## Desktop app

- **Star Desktop is built for Linux, Windows, and macOS.** All installers are in the v0.1.256 release. Linux x64 has an AppImage, `.deb`, `.rpm`, and tarball. Windows has setup `.exe` files. macOS has `.dmg` files for Apple Silicon and Intel.
- **The desktop app was checked, not used for real.** The Linux AppImage, `.deb`, `.rpm`, and tarball were unpacked and started for 8 seconds under a virtual display. The macOS and Windows installers were built by the release workflow, not run here. Nobody has done a full install-and-work session with each package yet.
- **Star Desktop is unsigned.** All three desktop builds are unsigned by decision, so your OS will warn you on first open. Allow the app in your security settings.

## Terminal app

- **macOS CLI builds are unsigned.** macOS may block `star` or `star-core` from `star-darwin-arm64.tar.gz` and `star-darwin-amd64.tar.gz` on first run. Open System Settings, Privacy & Security, and allow the file. The macOS launcher is ad-hoc signed, which still triggers a warning.
- **macOS and Windows CLI archives were built, not run.** Linux amd64 was unpacked and run here. The macOS and Windows archives were cross-built and need a smoke test on a real Mac and a real Windows machine before we call them proven. Windows was compiled, not run. Linux arm64 core was checked under qemu, but the arm64 launcher was not started.
- **Cloud runs use your account's models or a saved model key.** A cloud run works with your GenLabs account's models, or with a model key saved on the account. With your own key, no credits are needed. The cloud sandbox can install common packages.
- **Update checks use the latest GitHub release.** If a bad release is published, `star` will offer it on the next launch until it is pulled or marked as not latest. See [rollback.md](rollback.md).

## Star Web

- **Star Web needs a sign-in.** Open https://deca.genlabs.dev/star and sign in with your GenLabs account. Run `star login` in the terminal once to set up the CLI side. Signed out, the page shows a sign-in screen instead of your threads. When a session expires, cached account data is cleared and your unsent draft is kept.
- **A signed-in Star Web session was tested against the live API on 2026-12-29.** Sign-in, Workspaces, History, and adding, editing, and deleting a saved model provider all worked with no console errors. Signed out, the page asks you to sign in. This test did not cover teams with a second account, and it did not cover payments.
- **Local runs opened from another device are read-only.** If a run started on your laptop and you open that thread in the browser, you can read it, but you cannot prompt, answer, or stop it there. The page says so and hides the prompt box.

## Teams

- **Team threads can be private or public.** A team-public thread is shared with the team. A private thread is shared only with the people added to it.
- **Team threads are hidden by default.** Your session list shows your own threads. Team threads stay out of the way until you turn them on in Star Desktop, or ask for them in the terminal. If you expect to see a team thread and do not, this is why.
- **Team management is on the website.** Creating teams, inviting people, and changing roles happen at https://deca.genlabs.dev/star. Star Desktop and the terminal read team threads but do not manage teams.
- **Teams need a sign-in.** Without `star login`, team screens show a plain message asking you to sign in.

## Test suites

- **The test suites are not green.** This is the honest status on the branch:
  - App unit tests: 8 tests failed in 5 files, 9230 passed.
  - Server unit tests: 29 tests failed in 9 files, 10501 passed. The server integration suite did not run because unit tests stop the chain.
  - App browser tests: the run stopped early. 7 files passed, 1 failed to import, and 96 of 104 files did not run.
  - Go tests on v0.1.256, run the way CI runs them: 140 packages in the main command. 24 have no test files, 115 passed, and 1 failed (`internal/cmd`). The separate `internal/agent` run of `TestWakeup` passed with 10 tests. Top-level test counts: 4793 passed, 2 failed, 16 skipped. Counting subtests too: 8553 passed, 2 failed, 19 skipped. The splash contract check and `go build ./...` passed. Rust launcher tests pass.
  - `TestACPStdoutCarriesOnlyJSONRPC`: fails only in the CI run that measures code coverage, because the helper process it starts cannot write its coverage report after its output closes. It passes without coverage and does not show a bug in Star.
  - `TestACPOutlivesAnEditorThatStopsReading`: fails only in the CI run that measures code coverage, for the same reason. It passes without coverage and does not show a bug in Star.
  - Two skipped Go tests need a network endpoint: `TestRealAPIRunsAndRunToken` and `TestRealAPIStaleRetryIsReal` stay skipped unless `STAR_THREADS_API_URL` points at a local API server. The other skipped tests need tools this machine does not have (`gopls`, Docker, `zsh`), a macOS or Windows filesystem, an optional test switch, or are skipped by design.
- **Several failures are stale wording or missing tools.** Some tests still expect old Paseo text, one expects the old garbled wordmark, and some need tools that were not installed (`gh`, a Claude Code binary). That makes the count less scary, but the suites are still red.
- **Watchtower speed numbers were not re-measured.** The timing improvement is recorded from an earlier run, not from this build.
- **Two launcher desktop tests are ignored.** They need a desktop environment and were not run by the normal suite.

## What is not in this release

- Signed Star Desktop installers.
- Signed macOS CLI builds.
- A signed-off macOS and Windows CLI smoke test.
