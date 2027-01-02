# TUI render glitch proof

The terminal writer rewrote every bare line feed to a cursor-down move. Ultraviolet
also writes a bare line feed at the bottom of a scroll region to scroll by one
row. A cursor-down move does not scroll, so a frame that scrolled a chat row
left the old row behind and dropped the new one.

The fix rewrites bare line feeds to index (IND, `ESC D`), which keeps the
column and scrolls at the bottom margin of a scroll region.

## First pass: 80 and 40 columns

Captured from the real binary in `tmux` at 80x24 and 40x24 while a long answer
streamed in pieces and the chat auto-scrolled. `before-*` uses the unmodified
tree; `after-*` uses the fix. `after-*-final` shows the completed answer.

| Width | Before | After |
| --- | --- | --- |
| 80 columns | `before-80.png` (missing `func main() {`, broken code line) | `after-80.png`, `after-80-final.png` |
| 40 columns | `before-40.png` (merged words `lineng andkeeps`, missing code lines) | `after-40.png`, `after-40-final.png` |

## Second pass: 60, 100 and 120 columns, plus a mid-stream resize

All frames below come from the real Go binary built from this branch, run in a
real `tmux` pane at 24 rows. The model is a local OpenAI-compatible stub that
streams a long markdown answer with prose, a numbered list, a complete Go code
fence and a closing paragraph. No paid model or network API was used. The
scripted model only supplies text; the agent loop, renderer, TUI and newline
writer are production code.

Each run captured the answer while it was still streaming and after it ended:

- `after-60.png`, `after-100.png`, `after-120.png`: mid-stream prose and list.
- `after-60-code.png`, `after-100-code.png`, `after-120-code.png`: the full code
  fence while later text is still arriving.
- `after-60-final.png`, `after-100-final.png`, `after-120-final.png`: the
  completed answer after the turn footer and input box returned.
- `resize-120-to-60-before.png`: streaming at 120 columns before the resize.
- `resize-120-to-60-after.png`: the same answer reflowed to 60 columns while
  the stream continued.
- `resize-120-to-60-code.png`: code fence at 60 columns after the resize.
- `resize-120-to-60-final.png`: completed answer at 60 columns after the resize.

Checks on every width and the resize run:

- No merged words and no old text left under new text in any saved frame.
- Prose, list items and the opening and closing code fence lines are intact.
- Every line inside the code fence is present and readable at 60, 100 and 120
  columns.
- After the stream ends, the final frame is clean, shows the last paragraph and
  the turn footer, and the input box is ready again.
- The mid-stream resize keeps the answer readable and streams the rest cleanly
  at the new width.

The resize was done with `tmux resize-window` from 120 to 60 columns while the
answer was still streaming. The capture harness and scripted model are local
scratch files and are not tracked in the repository.
