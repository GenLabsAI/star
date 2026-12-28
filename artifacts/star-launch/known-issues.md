# Known issues

Read this before you install. These are the gaps that are real on January 1, 2026. None of them are hidden behind a "coming soon."

## Desktop app

- **macOS and Windows desktop installers are not built yet.** Today only Linux Star Desktop files are in the release. On macOS or Windows, `star` still runs in the terminal and still writes its config entry, but there is no desktop app to open from this release yet. The release workflow builds those installers; this release does not include them.
- **The Linux desktop app was checked, not used for real.** The AppImage, `.deb`, `.rpm`, and tarball were unpacked and started for 8 seconds under a virtual display. Nobody has done a full install-and-work session with each package yet.
- **Star Desktop is unsigned.** macOS and Windows builds will be unsigned by decision, so your OS will warn you on first open. Allow them in your security settings.

## Terminal app

- **macOS CLI builds are unsigned.** macOS may block `star` or `star-core` from `star-darwin-arm64.tar.gz` and `star-darwin-amd64.tar.gz` on first run. Open System Settings, Privacy & Security, and allow the file. The macOS launcher is ad-hoc signed, which still triggers a warning.
- **macOS and Windows CLI archives were built, not run.** Linux amd64 was unpacked and run here. The macOS and Windows archives were cross-built and need a smoke test on a real Mac and a real Windows machine before we call them proven. Windows was compiled, not run. Linux arm64 core was checked under qemu, but the arm64 launcher was not started.
- **Cloud runs need credits.** Star in the cloud runs on your GenLabs account. An account with no credits gets a plain message pointing to the credits page, and no cloud turn runs. A live cloud turn on a credited account is still unproven in our launch checks.
- **Update checks use the latest GitHub release.** If a bad release is published, `star` will offer it on the next launch until it is pulled or marked as not latest. See [rollback.md](rollback.md).

## Star Web

- **Star Web needs a sign-in.** Open [STAR WEB LINK] and sign in with your GenLabs account. The Star Web page address is still ccocks's decision. Run `star login` in the terminal once to set up the CLI side. Signed out, the page shows a sign-in screen instead of your threads. When a session expires, cached account data is cleared and your unsent draft is kept.
- **No live signed-in Star Web session was tested against the live API.** The browser check used a local build with fixture data and a mocked API. The page works in that setup. It has not been checked end to end with a real account in a browser.
- **Local runs opened from another device are read-only.** If a run started on your laptop and you open that thread in the browser, you can read it, but you cannot prompt, answer, or stop it there. The page says so and hides the prompt box.

## Teams

- **Team threads are hidden by default.** Your session list shows your own threads. Team threads stay out of the way until you turn them on in Star Desktop, or ask for them in the terminal. If you expect to see a team thread and do not, this is why.
- **Team management is on the website.** Creating teams, inviting people, and changing roles happen at [STAR WEB LINK]. Star Desktop and the terminal read team threads but do not manage teams.
- **Teams need a sign-in.** Without `star login`, team screens show a plain message asking you to sign in.

## Test suites

- **The test suites are not green.** This is the honest status on the branch:
  - App unit tests: 8 tests failed in 5 files, 9230 passed.
  - Server unit tests: 29 tests failed in 9 files, 10501 passed. The server integration suite did not run because unit tests stop the chain.
  - App browser tests: the run stopped early. 7 files passed, 1 failed to import, and 96 of 104 files did not run.
  - Go tests for the touched packages pass, including the updated exit banner test. Rust launcher tests pass. The splash contract check passes.
- **Several failures are stale wording or missing tools.** Some tests still expect old Paseo text, one expects the old garbled wordmark, and some need tools that were not installed (`gh`, a Claude Code binary). That makes the count less scary, but the suites are still red.
- **Watchtower speed numbers were not re-measured.** The timing improvement is recorded from an earlier run, not from this build.
- **Two launcher desktop tests are ignored.** They need a desktop environment and were not run by the normal suite.

## What is not in this release

- macOS and Windows Star Desktop installers.
- A proven signed-in Star Web session against the live API.
- A signed-off macOS and Windows CLI smoke test.
