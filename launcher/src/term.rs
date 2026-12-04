//! Terminal mode sequences the launcher writes outside the splash renderer.
//!
//! Everything the splash paints goes through [`crate::splash::Splash`], which
//! owns its cell buffer and repaints it in full. The sequences here change the
//! terminal's *mode* rather than its cells: taking the alternate screen at
//! startup, and handing the terminal back when the splash is over.
//!
//! Both are part of the launcher/core contract documented in
//! `SPLASH_REGRESSIONS.md`. The Go core writes the same sequences before it
//! starts its renderer (see `handoffResetSeq` and `restoreTerminalSeq` in
//! `internal/cmd/splash_handshake.go`), because either binary can be older
//! than the other after an in-place update. Neither side may assume what the
//! other left behind. A test in the Go package parses `HANDOFF` out of this
//! file and fails if the two sides drift apart.

/// Take the alternate screen and put it in the state the splash assumes.
///
/// The scroll region is reset first: with a region inherited from vim or a
/// pager, frames written below its last row scroll the screen, and the next
/// frame then paints against a moved grid.
pub const ENTER: &[u8] =
    b"\x1b[?1049h\x1b[?25l\x1b[48;2;0;0;0m\x1b[r\x1b[H\x1b[2J";

/// The mode state one program hands another over in: default SGR and scroll
/// region, mouse tracking, focus reporting and bracketed paste off.
///
/// It deliberately does not touch the alternate screen, the cursor or a cell.
/// The splash owns the alternate screen for the whole launch and the core takes
/// it without leaving it first: the core's renderer clears the buffer it
/// inherits and composes its first frame from an empty model, addressing every
/// cell absolutely. Leaving the screen here would show the shell for as long as
/// the core takes to start - a flash of someone else's screen in the middle of
/// a launch - and leaving and re-entering twice is the pattern that lets a
/// terminal restore a stale buffer. Nothing needs the screen to change hands
/// visibly, so nothing changes it.
///
/// The kitty keyboard stack is left alone: the renderer pushes and pops its own
/// level, and popping one here would take away a level a program the user
/// suspended before the launch had pushed. That is state, not a mode.
pub const HANDOFF: &[u8] = b"\x1b[0m\x1b[r\
\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\
\x1b[?1004l\x1b[?2004l";

#[cfg(test)]
mod tests {
    use super::*;

    fn count(haystack: &[u8], needle: &[u8]) -> usize {
        haystack
            .windows(needle.len())
            .filter(|window| *window == needle)
            .count()
    }

    fn contains(haystack: &[u8], needle: &[u8]) -> bool {
        count(haystack, needle) > 0
    }

    // The launcher takes the alternate screen once, for its own lifetime, and
    // never gives it up during a launch: the core draws on the screen it
    // already has. Handing over by leaving would flash the shell on screen
    // while the core starts, and a leave/enter pair is the pattern that lets a
    // terminal restore a stale buffer over the UI.
    #[test]
    fn only_enter_takes_the_alternate_screen() {
        assert_eq!(count(ENTER, b"\x1b[?1049h"), 1);
        assert_eq!(count(ENTER, b"\x1b[?1049l"), 0);
        assert_eq!(count(HANDOFF, b"\x1b[?1049h"), 0);
        assert_eq!(count(HANDOFF, b"\x1b[?1049l"), 0);
    }

    // A handoff that paints would race the core's first frame, and one that
    // moves the cursor would leave the splash's last cell as the place the UI
    // is anchored to. The core addresses every cell absolutely and clears the
    // buffer itself, so the handoff writes neither.
    #[test]
    fn handoff_paints_nothing_and_moves_no_cursor() {
        for sequence in [
            b"\x1b[2J".as_slice(),
            b"\x1b[H",
            b"\x1b[1;1H",
            b"\x1b[?25h",
            b"\x1b[?25l",
        ] {
            assert!(
                !contains(HANDOFF, sequence),
                "the handoff must not write {sequence:?}"
            );
        }
    }

    // Everything the splash, or a program the user ran before it, can leave
    // switched on has to be switched off again before the core starts. SGR
    // matters most: the core's renderer tracks the pen it has written and
    // skips a change to the state it assumes, so a pen left set by the splash
    // would colour the first frame of the UI.
    #[test]
    fn handoff_resets_every_mode_it_can_meet() {
        for expected in [
            b"\x1b[0m".as_slice(), // default SGR
            b"\x1b[r",             // default scroll region
            b"\x1b[?1000l",          // mouse tracking off
            b"\x1b[?1002l",
            b"\x1b[?1003l",
            b"\x1b[?1006l", // SGR mouse encoding off
            b"\x1b[?1004l", // focus reporting off
            b"\x1b[?2004l", // bracketed paste off
        ] {
            assert!(
                contains(HANDOFF, expected),
                "the handoff is missing {expected:?}"
            );
        }
    }

    // The kitty keyboard stack is state, not a mode: the renderer pushes and
    // pops its own level, and popping one here would take away a level a
    // program the user suspended (an editor, a pager) had pushed.
    #[test]
    fn handoff_leaves_the_kitty_keyboard_stack_alone() {
        assert!(!contains(HANDOFF, b"\x1b[<u"));
        assert!(!contains(HANDOFF, b"\x1b[>1u"));
    }
}
