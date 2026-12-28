# TUI glitch proof (v0.1.254 before / fixed after)

All captures came from the real Go binary in `tmux -L e85b` (Linux, TERM=xterm-256color). Raw `tmux capture-pane -p -e -N` dumps are kept next to the PNGs. PNGs were rendered with `render_tmux.py` using pyte and JetBrains Mono.

## Before and after

| Glitch | Before | After |
| --- | --- | --- |
| Commands dialog, opaque background | `before/commands-120x34.png` | `after/commands-120x34.png` |
| Commands dialog on a transparent terminal (wallpaper colour shows through in before) | `before/commands-120x34-transparent.png` | `after/commands-120x34-transparent.png` |
| Search dialog after two queries (`sql: database is closed` before, results after) | `before/search-120x34.png` | `after/search-120x34.png` |
| Exit banner / welcome at 20x30 (wordmark split and wrapped before) | `before/exitbanner-20x30.png` | `after/exitbanner-20x30.png` |
| Exit banner at 80x24 | `before/exitbanner-80x24.png` | `after/exitbanner-80x24.png` |
| Welcome / landing at 120x34 | `before/welcome-120x34.png` | `after/welcome-120x34.png` |

`commands-120x34-transparent.png` fills cells without an explicit background with a magenta wallpaper colour. Before the fix the dialog interior and border were transparent (wallpaper showed through). After the fix every cell in the dialog rectangle has the dialog background.

## Sweep (after)

Screens captured after the wildcard sweep at three sizes:

- `after/sweep140/` — 140x40 (wide)
- `after/sweep80/` — 80x24 (normal)
- `after/sweep48/` — 48x18 (narrow)

Each directory has PNG and ANSI captures for: Commands (`se`), Sessions, Switch Model, Notification Style, Open Team Thread, Help and the Commands `quit` filter. They were checked for overlap, ghost text, clipped text and cursor placement.

## What could not be reproduced here

The amber row shifted left in screenshot 1 is a Windows console LF-to-CRLF mapping fault. Linux tmux does not map LF to CRLF, so the Linux before capture does not show the row shift. `internal/cmd/newline_safe_test.go` checks that renderer output contains no bare line feed outside an escape string, so that mapping is a no-op after the fix. The Windows console itself was not available here.

## Commands used

```sh
# Commands
tmux -L e85b new-session -d -s cmdf -x 120 -y 34 -c /tmp/stwork \
  "env TERM=xterm-256color HOME=/tmp/sthome CRUSH_GLOBAL_DATA=/tmp/stg/data \
   CRUSH_GLOBAL_CONFIG=/tmp/stg/config CRUSH_DATA_DIR=/tmp/stg/data /tmp/star-core-fixed2"
# then send '/' and 'se', wait, capture-pane -p -e -N

# Search (reproduces the closed DB on the old binary)
# '/' -> 'se' -> Enter -> type 'hell', wait 1.5s -> type 'o', wait 2s

# Exit banner
# send C-c twice with remain-on-exit on, then capture
```
