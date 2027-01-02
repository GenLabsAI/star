# TUI render glitch proof

The terminal writer rewrote every bare line feed to a cursor-down move. Ultraviolet
also writes a bare line feed at the bottom of a scroll region to scroll by one
row. A cursor-down move does not scroll, so a frame that scrolled a chat row
left the old row behind and dropped the new one.

Captured from the real binary in `tmux` at 80x24 and 40x24 while a long answer
streamed in pieces and the chat auto-scrolled. `before-*` uses the unmodified
tree; `after-*` uses the fix. `after-*-final` shows the completed answer.

| Width | Before | After |
| --- | --- | --- |
| 80 columns | `before-80.png` (missing `func main() {`, broken code line) | `after-80.png` |
| 40 columns | `before-40.png` (merged words `lineng andkeeps`, missing code lines) | `after-40.png` |
