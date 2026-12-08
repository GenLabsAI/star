# Image block proof

The transcript used to draw an image result at full size, so a tall
screenshot took most of the screen every time the turn was on screen. The
image is now a block: a one-line header, a thumbnail capped at seven rows,
space to expand and collapse, and `o` to open the full-resolution file in the
browser.

These frames come from Star's own byte stream on a real pty (170x50 cells,
10x20 px cells), captured at 1700x1000. No frame is drawn by the harness: it
feeds the pty output into a terminal emulator (`pyte`) and rasterises the
cells it gets back.

| Frame | Caption |
| --- | --- |
| `image-collapsed-1700x1000.png` | Collapsed: a 1280x4000 screenshot is a one-line header plus a seven-row thumbnail. |
| `image-expanded-1700x1000.png` | The same image after space: the header says "space to collapse" and the full drawing follows. |
| `image-header-1700x1000.png` | The header line: file name, pixel size, and both keys. |

Reproduce it:

```sh
STAR_CORE=/path/to/star-core ./harness/run-proof.sh
```

`harness/record.py` runs Star in a pty, sends the prompt once the composer is
up, moves to the image row, presses space, and captures the frames. The
harness needs `pyte` and `pillow`, and a built `star-core`. The model is
scripted (`harness/scripted-model.py`): there is no model credential on the
machine that made the recording, so a fixed `view` call stands in for the LLM.
Everything below the model — the view tool, the transcript block, the keys —
is real.

The recording terminal has no Kitty graphics, so the block paints with the
existing block renderer. The `o` path is not in these frames: this VM has no
browser to open. `internal/ui/chat/tool_image_test.go` covers the file write,
the notice with its path, and the no-browser message.
