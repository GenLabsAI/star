# Splash Regression Notes

Last updated: 2026-12-05

This file is the short memory for splash bugs that keep returning. Read it
before changing `launcher/src/splash.rs`, `launcher/src/main.rs`, or the
launcher/core handoff.

## 0. The contract gate (read this first)

The splash has regressed often enough that its files are pinned. CI and
`go test ./internal/cmd` run `internal/splashguard`, which fails when:

- a pinned file changed since it was last acknowledged,
- a splash file was added without a pin,
- the handoff sequences drift apart, or grow a screen, paint or cursor
  operation,
- a view stops declaring a fullscreen frame,
- the core writes a cell or moves the cursor directly (`\x1b[2J`, `\x1b[H`,
  showing or hiding the cursor) instead of leaving every cell to its
  renderer,
- the launch stops going through `launchUI`, which owns the release, the
  workspace wait, the mode reset and the renderer start, in that order,
- the launcher enters the alternate screen anywhere but `term::ENTER`, or
  leaves it outside the terminal-restore helpers and the relaunch path in
  `main`,
- the launcher takes the screen or hands it over outside an `if splash`
  branch, so a one-shot command steals the screen again,
- a guard test named in `internal/splashguard/splashguard.go` is removed,
  renamed, skipped or left without assertions.

A failure is not an error to work around. Read the invariant it names, then
re-pin deliberately:

```sh
go run ./tools/splashguard -update \
  -reason "what changed and why it cannot bring a splash bug back"
```

`-update` refuses to write without a reason, and refuses to re-pin a tree
that still breaks an invariant. The reason is recorded in
`launcher/splash_contract.json` with the new hashes. If the change fixes a
bug, add a section below as well: this file is the part of the contract a
human reads.

## 1. Ghost STAR / stale splash cells

### Symptoms

- Two STAR wordmarks are visible, usually with a dim older one behind or to
  the left of the new one.
- Old splash content remains at the start of the splash, or after the splash
  has handed off to the Go UI.
- The stale content can appear in the very first visible frame, not only
  after a late terminal restore.

### Cause

The terminal can restore its previous alternate-screen buffer at any time.
An incremental cell diff only writes changed cells, so cells that a new frame
considers blank are left showing the old buffer.

A second request for the alternate screen after the launcher has already
entered it is not a no-op either (section 9). xterm clears the buffer on the
way in, which wipes the splash mid-handoff; Windows Terminal rebuilds it at
the size the window had when the session started
(microsoft/terminal#20820), which leaves a clipped, stale frame under the UI.

### Required invariants

1. `Splash::frame` paints every cell in the current offscreen buffer on every
   frame. Do not reintroduce a diff-only fast path for the splash.
2. Never write the bottom-right cell. That cell can scroll the terminal.
3. Reset the scroll region before painting, and keep all splash painting
   inside the alternate screen.
4. The launcher owns the alternate screen for the whole launch. It enters it
   once, paints the splash on it, and hands it to the core **without leaving
   it**: the core draws on the same screen and clears it with its own renderer.
   Leaving and re-entering (`?1049l` then `?1049h`) is what shows the shell in
   the middle of a launch and what lets a terminal restore a stale buffer over
   a live screen. Never leave the screen in a handoff, and never ask for it a
   second time: the launcher sets `STAR_LAUNCHER_ALT_SCREEN=1` and the core
   drops the renderer's redundant entry (section 9). A direct launch, or one from
   a launcher that predates the variable, still enters the screen itself.
5. The handoff resets every mode, and touches nothing else: default SGR and
   scroll region, mouse tracking, focus reporting and bracketed paste off, and
   the kitty keyboard stack popped. The launcher writes it (`term::HANDOFF`)
   and the core writes it again (`handoffResetSeq`) before its renderer starts,
   so neither binary depends on what the other one left behind. A pen left set
   by the splash would colour the UI's first frame, because the renderer skips
   a change to the pen state it assumes.
6. The core never paints before its renderer starts, and its first frame is
   full. Its splash view declares `AltScreen` on the very first frame, which
   puts the renderer in fullscreen mode (absolute cell addressing) before it
   writes a cell; the renderer drops its model, the first size asks for a full
   clear, and the frame is composed from an empty model. Fullscreen is a mode
   of the renderer, not a request for the terminal's screen: when the launcher
   already owns it, no alternate-screen sequence is written (section 9). The
   core writes no cells of its own, ever.
7. A splash fix only reaches users when both binaries are updated. The
   launcher renders the splash; the Go core cannot make an old launcher paint
   differently.

Relevant fixes:

- `de4a9990` - keep the splash off the bottom-right cell and reset the
  scroll region.
- `a6895b1a` - repaint the first frame and keep Bubble Tea off the splash.
- `2a710f6f` - erase late alternate-screen restores.
- `4c147644` - repaint fully and keep the alternate screen through handoff.
- `4b40d0f7` - gate the core's alternate-screen request on the launcher
  handshake; clear closed dialog cells.

### Regression checks

```sh
cargo test --release --manifest-path launcher/Cargo.toml \
  first_frame_clears_a_stale_screen -- --nocapture
cargo test --release --manifest-path launcher/Cargo.toml \
  late_stale_restore_is_erased_at_any_time -- --nocapture
cargo test --release --manifest-path launcher/Cargo.toml \
  every_frame_is_a_full_repaint -- --nocapture
cargo test --release --manifest-path launcher/Cargo.toml \
  never_uses_the_bottom_right_cell -- --nocapture
```

For the handoff, run the single Go test:

```sh
CGO_ENABLED=0 go test ./internal/cmd \
  -run '^TestSplashModelAlwaysDeclaresAltScreen$' -count=1
```

Do not run `go test ./...`; run one package/test at a time.

In a captured launcher session, every pure splash frame must contain exactly
one wordmark, and the stream must contain exactly one `?1049h` request: the
launcher's. A second one at the handoff is the bug in section 9.

## 2. Light sweep on the left instead of the wordmark centre

### Symptoms

- The travelling bloom appears near the left edge of the terminal while the
  wordmark is centred.
- At `IGNITE_MS / 2` the brightest bloom cell is not at the wordmark centre.

### Cause

`sweep` is a **wordmark-local** x coordinate. The bloom is painted into the
screen cell buffer, so using `sweep` directly places the bloom near the left
edge of the screen. This is the old v0.1.89 behaviour:

```rust
let x0 = ((sweep - 9.0) as isize)...;
let x1 = ((sweep + 9.0) as isize)...;
let d = x as f64 - sweep;
```

### Fix

Shift the bloom into screen coordinates once, and use that value for the
bounds and the distance calculation:

```rust
let sweep_x = l.left as f64 + sweep;
let x0 = ((sweep_x - 9.0) as isize)...;
let x1 = ((sweep_x + 9.0) as isize)...;
let d = x as f64 - sweep_x;
```

The wordmark's own illumination still uses local `sweep`. Do not shift the
wordmark coordinates a second time.

The bloom starts outside the wordmark and exits to the right: that movement
is intentional. The regression is that the bloom is off-centre at the
midpoint. If it never reaches the centred midpoint, check the launcher binary
before changing the animation.

### Regression check

```sh
cargo test --release --manifest-path launcher/Cargo.toml \
  light_sweep_is_centred_on_the_wordmark -- --nocapture
```

At 100 columns the test expects the bloom at x=50, the wordmark centre. The
old code leaves it on the left.

Relevant fix: `30c12f61` (`fix(splash): center the travelling bloom on the
wordmark`).

## 3. Stale text after closing a dialog

This one lives in the Go core, but it is part of the same family of repaint
bugs.

### Symptoms

- Closed dialogs or command-palette rows remain painted over the chat.
- The stale text survives until an unrelated repaint.

### Cause

The dialog overlay and the chat blit cache can disagree about which cells are
blank. Closing a dialog must invalidate the cached frame and repaint the
underlying cells, including cells that were covered only by the dialog.

### Fix

Keep dialog rendering derived from the current model; invalidate the chat
cache when a dialog closes; and never let the blit skip a frame that must
erase previously painted cells. See `internal/ui/model/ui.go`,
`internal/ui/model/chat.go`, and `internal/ui/dialog/dialog.go`.

### Regression checks

```sh
CGO_ENABLED=0 go test ./internal/ui/model \
  -run '^(TestDialogCloseClearsPaintedCells|TestChatBlitSkipsUnchangedFrame|TestView_DialogDisablesCache)$' \
  -count=1
CGO_ENABLED=0 go build ./...
```

## 4. Small glyph above the wordmark

The splash intentionally has no small breathing glyph directly above the
wordmark. It read as clutter next to the mark. The surrounding starfield is
still allowed to twinkle; only the centred icon above the logo is removed.

If the icon is reintroduced, the regression test below will fail:

```sh
cargo test --release --manifest-path launcher/Cargo.toml \
  no_glyph_above_the_wordmark -- --nocapture
```

## 5. UI drawn off its layout after the handoff

### Symptoms

The whole interface is offset from where it should be: rows sit one line low,
and on terminals where a line feed keeps the cursor column the first frame
also starts at the wrong column, so the UI looks shoved toward one edge. A
centred dialog is centred in that displaced frame, so it does not land in the
middle of the screen. Splash pixels can also survive under rows the UI leaves
blank.

### Cause

The core's splash view declared an inline (non-fullscreen) frame whenever a
launcher started it, so Bubble Tea's renderer positioned rows with relative
cursor moves from wherever the splash happened to leave the cursor, and erased
only from that point down. The core also wrote its own erase
(`clearHandoffScreen`) on top of the renderer's model of the screen, so the two
disagreed about which cells were blank. Neither side had a defined cursor or a
defined screen.

### Fix

The renderer must start from a state it established itself, not from the
cursor the splash left behind:

- `launcher/src/main.rs` writes `term::HANDOFF` before it signals the release.
  It resets every mode and deliberately does not move the cursor.
- `internal/cmd/root.go` calls `resetTerminalModes` (in
  `splash_handshake.go`, which writes the same sequence) after a
  launcher-owned release, before `program.Run`. The core does this itself so an
  older launcher cannot leave the UI misaligned or miscoloured.
- The splash view declares `AltScreen` from its first frame, so the renderer
  is in fullscreen mode and addresses rows absolutely before anything is
  painted. It never anchors a frame to the cursor.

`clearHandoffScreen` (`\x1b[H\x1b[2J`) is gone on purpose. It papered over a
renderer that anchored its first frame to the cursor; the renderer no longer
anchors anything. A direct write from the core is one more thing that can
disagree with the renderer's model of the screen, and it is not needed: the
first fullscreen frame clears the inherited buffer (invariant 6). Do not
reintroduce it.

### Regression checks

```sh
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./internal/cmd -run 'TestSplash|TestLauncherHandshake' -count=1
cd launcher && cargo test --release
```

Run the released launcher in a pty and compare it with a directly launched
core: both must put the header art on rows 1-4 and the status bar on the
second-to-last row, and a centred dialog must sit at `(cols - width) / 2`.

## 6. UI rendered inline through the launcher

### Symptoms

The layout is wrong once the UI appears, most visibly on Windows consoles: a
centred dialog is not in the middle of the screen and parts of the frame look
pushed toward one edge. Rows can staircase sideways, and resizing does not
repair it.

### Cause

When the launcher owns the alternate screen, the core told its UI not to
declare a fullscreen view (`SetAltScreen(false)`). Bubble Tea then renders in
**inline** mode: frames are positioned with relative cursor moves, hard tabs
(`\x1b[nZ`) and bare newlines instead of absolute cell addressing. That
relies on the terminal treating a line feed as a carriage return and on its
tab stops matching the renderer's model. Windows consoles and ConPTY do
neither the same way, so the frame is written off its layout.

### Fix

Every view the core renders declares `AltScreen` (fullscreen) - the splash's
first frame included - so every cell is addressed absolutely, the same way a
directly launched core renders, and no frame is ever positioned relative to a
cursor the core did not place. Because the core keeps the screen it inherited
and is fullscreen before it paints (invariants 4 and 6), it never flips
between inline and fullscreen mid-stream either.

### Regression checks

```sh
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./internal/cmd -run 'TestSplash|TestLauncherHandshake' -count=1
```

Capture the launcher in a pty and assert the UI's frames use absolute cursor
positioning (`\x1b[<row>;<col>H`), not `\x1b[<n>Z` or tab-based movement, and
that a centred dialog sits at `(cols - width) / 2` at more than one size.

## 7. Core updated, launcher left behind

The updater in `launcher/src/update.rs` installs `star-core` into a versioned
directory. Every launch installs a newer release there before the core starts,
unless the user turned it off with `star --auto-update off`. That is the same
versioned install the on-demand path uses, so a session that is already open
keeps the file it started from.

The launcher never replaces itself. As a result, `star-core --version` can
report the latest release while the splash is still being drawn by an older
launcher.

If a splash bug "comes back" on a new version:

1. Confirm the installed `star` launcher and `star-core` came from the same
   release archive, not just that the core reports the new version.
2. Replace both binaries if either is stale, then restart Star.
3. Only then investigate the renderer.

The release archive must be checked with both binaries present:

```sh
sha256sum star-linux-amd64.tar.gz
tar -tzf star-linux-amd64.tar.gz
./star-linux-amd64/star-core --version
```

Compare the archive hash with the published `checksums.txt`. Run the released
launcher, not only a locally built one, and capture the opening frames.

## 8. The handoff contract

Two binaries share one terminal. Everything above is easier to keep right if
the contract between them stays small enough to check:

1. **One writer at a time.** While the launcher animates the splash it is the
   only process writing to the terminal. The core detaches stderr before any
   startup work runs, so the shell it executes for config (`crushrc` is Bash)
   and the children that inherit it cannot paint over the banner.
2. **Modes, not cells.** The handoff resets the terminal's modes and writes no
   cell (invariant 5). No program writes cells outside a renderer.
3. **One screen, one owner at a time.** The launcher opens the alternate
   screen and the core takes that same screen over; the core never asks for it
   again (section 9), and nobody leaves it during a launch, so no frame is
   ever painted on a screen the other program restored.
4. **No shared cursor.** Every frame is addressed absolutely because the view
   is fullscreen from its first frame. Nothing depends on where a previous
   program left the cursor.
5. **Keep the pixels until the core can paint.** The core does not start its
   renderer when the launcher releases the terminal; it starts it when the
   workspace is ready (`root.go` waits for `initialize`). Until then the
   launcher's last frame stays on screen, so a slow config, database or
   provider fetch shows the splash instead of a blank screen, and the splash is
   replaced by the UI within one frame.
6. **Modes, not state.** The handoff resets modes and leaves state it did not
   create alone, including the kitty keyboard stack: the renderer pushes and
   pops its own level, and popping one here would take away a level a program
   the user suspended (an editor, a pager) had pushed.

### Version skew

The updater replaces `star-core` but not the running `star` launcher (section
7), so a user can run a core from this release with a launcher from any earlier
one. The contract is designed for that:

- A launcher from before `term::ENTER` hands over on the main screen and lets
  the core enter the alternate screen itself: harmless, because that is what
  the core still does when no one claims the screen.
- A launcher from `term::ENTER` to before this release takes the alternate
  screen but does not set `STAR_LAUNCHER_ALT_SCREEN`. A core from this release
  cannot tell it from a pre-`term::ENTER` launcher, so it asks for the screen
  again - section 9. Replace the launcher; a core-only update cannot fix this
  pair.
- A new launcher with an old core is harmless for layout, but that core still
  asks for the screen twice and ignores `STAR_LAUNCHER_ALT_SCREEN` (section
  9). Updating the core fixes the stale first frame; the launcher cannot
  filter another process's output.

The launcher does not update itself (section 7), so a launcher fix reaches a
user only when they replace `star` / `star.exe` from the release archive. A
splash fix that depends on the launcher's screen behaviour is not delivered by
the core's auto-update.

That is why the core resets the modes for itself even though the launcher
already does it. Removing it would make correctness depend on the launcher's
version again.

### Known limits

- `detachStderr` is a no-op on Windows: a child there shares the console, so a
  startup child that writes to stderr can still land on the splash. Closing it
  needs handle inheritance work and a Windows console to verify it on.
- The Go splash model paints nothing itself; it is a placeholder for the
  launcher's frame. The launcher's last frame is what stays on screen while the
  workspace initializes, so it is frozen rather than animated during that
  time.

### Regression checks

```sh
cd launcher && cargo test --release only_enter_takes_the_alternate_screen
cd launcher && cargo test --release handoff_paints_nothing_and_moves_no_cursor
CGO_ENABLED=0 go test ./internal/cmd \
  -run 'TestSplash|TestLauncherHandshake|TestHandoff|TestInterruptRestore' -count=1
```

In a pty, run the launcher and a directly launched core at the same size and
their settled screens must be identical. Repeat from a fake launcher that
paints junk on the alternate screen, sets a scroll region and leaves the
cursor in the bottom-right corner: the screen must still be identical. The
stream must contain exactly one `?1049h` - the launcher's - and no `?1049l`
before the UI's first frame. A second `?1049h` at the handoff is the bug in
section 9.

## 9. Stale, clipped UI for a second after the splash

### Symptoms

- The first UI frame is shifted or clipped, or has pieces of the splash or of
  the previous screen showing through, and it corrects itself after a second
  or so without a key press.
- Most visible in Windows Terminal, and after the window was resized while
  the splash was on screen.

### Cause

The launcher entered the alternate screen for the splash and handed that
screen to the core. When the core's first fullscreen view began, its renderer
asked the terminal for the alternate screen a second time. That is not a
no-op:

- xterm clears the buffer on every entry, which wipes the splash in the
  middle of the handoff.
- Windows Terminal builds a new buffer for a repeated request and takes its
  size from the viewport at launch (microsoft/terminal#20820, fixed upstream
  in #20825 but present in the versions users run). A window resized during
  the splash therefore gets a launch-size buffer, and the current-size frame
  is clipped: the cells outside it keep what the terminal had. A later repaint
  refreshes the cells it covers and a later resize rebuilds the buffer, which is
  the "corrects itself after a second" report.

An earlier fix (`4b40d0f7`) avoided the second request by turning the view
inline when the launcher owned the screen. That stops the clear, but inline
frames are positioned relative to a cursor the core never placed, which is
section 6. The fullscreen view is not the problem; the mode change is.

### Fix

The launcher sets `STAR_LAUNCHER_ALT_SCREEN=1` on the core's environment when
it took the screen for the splash ("0" for a one-shot command). The core keeps
declaring every view fullscreen and wraps the renderer's output in
`launcherScreenWriter` (`internal/cmd/splash_screen.go`), which drops that
one redundant entry and forwards every other byte - including a leave and the
enter after it, which is how suspending the program (ctrl+z) hands the shell
the screen and takes it back. The wrapper
still implements `term.File`, so Bubble Tea keeps querying the window size and
the color profile through it. A direct launch, or one from a launcher that
predates the variable, keeps the old behaviour and enters the screen itself.

### Regression checks

```sh
CGO_ENABLED=0 go test ./internal/cmd \
  -run 'TestRendererOutput|TestLauncherHandshakeReadsTheScreenOwnership' -count=1
```

In a pty capture of a launcher launch (the section 8 check), the stream must
contain exactly one `?1049h` - at the start, from the launcher - and no
`?1049l` before the UI's first frame. The first UI frame must be a full clear
and repaint (`\x1b[H\x1b[2J` followed by every row), and the settled screen
must equal a directly launched core's at the same size.

## 10. Rows shift left on Windows consoles

### Symptoms

Selected rows and labels are drawn at the left edge instead of inside their
dialog, the sidebar labels and status box are misplaced, and old cells stay on
screen. It happens on Windows conhost or ConPTY, most clearly with a dialog
open.

### Cause

Ultraviolet moves the cursor down one to three rows with a bare line feed and
assumes the terminal keeps the column. Windows conhost and ConPTY can translate
LF to CRLF unless `DISABLE_NEWLINE_AUTO_RETURN` is set. The cursor lands in
column 0, and the relative left moves that follow are measured from the wrong
column, so rows shift left and stale cells remain.

### Fix

The renderer output is wrapped in `newlineSafeWriter`
(`internal/cmd/newline_safe.go`) for both the direct and launcher-owned
output. It rewrites each bare line feed outside an escape string to a
cursor-down sequence (`CSI n B`). A CRLF pair and a line feed inside CSI, OSC,
DCS, APC, PM or SOS pass through unchanged. The writer implements `term.File`,
so Bubble Tea still reads the window size, the color profile and the Windows
console mode through it. Interactive editors and shells keep the real terminal
handles so their own newlines are not rewritten.

### Regression checks

```sh
CGO_ENABLED=0 go test ./internal/cmd \
  -run 'TestNewlineSafeWriter|TestRendererOutput' -count=1
```

The writer's output for a renderer frame must contain no bare line feed
outside an escape string, so an LF-to-CRLF mapping is a no-op for it.

## 10. Old box-drawing wordmark in the splash

### Symptoms

The Rust splash painted the old 18-cell box-drawing STAR wordmark while the
TUI header draws the clean 23-cell block mark, so the app showed two
different logos during startup.

### Cause

`launcher/src/splash.rs` kept its own pinned copy of the old `WORDMARK`
string. The TUI wordmark was replaced in `internal/ui/logo/letterforms.go`
as a separate pass, and the launcher copy was left behind.

### Fix

`WORDMARK` now matches `renderStarWordmark` exactly, three rows of 23 cells.
The sweep travels across `w - 1` cells so the odd-width mark's midpoint lands
on its centre cell, which keeps the bloom centred check true. The layout,
starfield exclusion box and hairline width all compute from
`wordmark_width()`, so they follow the new size automatically.

Regression check: `cargo test --release --manifest-path launcher/Cargo.toml`
includes `wordmark_matches_the_app_logo` and
`light_sweep_is_centred_on_the_wordmark`.

## When a splash report arrives

- Ask which binary is installed, not just which core version is printed.
- Reproduce from the released archive.
- Capture the first 1-2 seconds, not only the settled screen.
- Check: one wordmark per splash frame, no stale cells, exactly one `?1049h`
  (the launcher's) with no second one at the handoff and no `?1049l` before
  the UI is up, and the bloom centred at the midpoint.
- Check the layout the core draws, not only the banner: header art on rows
  1-4, status bar on the second-to-last row, dialogs centred. A wrong row is
  a handoff bug, not a layout bug.
- Run the focused test that matches the symptom before changing the renderer.
- Never paper over a renderer bug by hiding the splash or weakening a test.
