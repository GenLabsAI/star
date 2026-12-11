# Image block proof

An image result in the transcript has exactly two choices now: the small
thumbnail shown inline, and the full-resolution picture opened in the
browser. There is no full-size drawing in the terminal.

A double click on the block opens the original in the default browser. The
`o` key no longer opens it, and space no longer expands it: the block has no
second state.

These frames come from Star's own byte stream on a real pty (170x50 cells,
10x20 px cells), captured at 1700x1000. No frame is drawn by the harness: it
feeds the pty output into a terminal emulator (`pyte`) and rasterises the
cells it gets back. The double click is a real SGR mouse press and release
pair on the image's header row.

| Frame | Caption |
| --- | --- |
| `image-thumbnail-1700x1000.png` | The thumbnail: one header line and seven rows of picture, 1280x4000 scaled down. |
| `image-opened-1700x1000.png` | After a double click: `opened in your browser; the image is at …` on the same block. |
| `image-after-space-and-o-1700x1000.png` | After space and `o`: byte-identical to the frame above, so neither key has a full-size view or an open action. |
| `image-header-1700x1000.png` | The header line, enlarged: file name, pixel size, and the only action, `double-click to open`. |
| `image-two-choices.gif` | The three frames above in order, with captions. |

`open.txt` is what the platform's file handler received. This VM has no
browser, so the harness puts a small `xdg-open` in front of `PATH` that
records the file and returns success. The double click wrote the original
bytes to a private temporary file and passed **that** file to the handler:
`PNG image data, 1280 x 4000`, the full resolution, not the thumbnail. On a
desktop the same call reaches the default browser.

Reproduce it:

```sh
STAR_CORE=/path/to/star-core ./harness/run-proof.sh
```

`harness/record.py` runs Star in a pty, sends the prompt once the composer is
up, captures the thumbnail, finds the image header row, and sends a real
double click to it. It then presses space and `o` and fails if the block
changes or the old hints appear. The harness needs `pyte` and `pillow`, and a
built `star-core`. The model is scripted (`harness/scripted-model.py`): there
is no model credential on the machine that made the recording, so a fixed
`view` call stands in for the LLM. Everything below the model — the view
tool, the transcript block, the mouse, the keys — is real.

`harness/open-in-browser.js` is optional. Point `PW_MODULE` at a Playwright
install and the `xdg-open` wrapper will also open the file in headless
Chromium and save what the browser shows. It was not used for these frames
because this VM lacks the shared libraries Chromium needs.

`internal/ui/chat/tool_image_test.go` covers the same rules without a
terminal: the thumbnail is capped, space cannot expand it, `o` does nothing,
and a double click writes the full image, calls the opener, and reports the
path.
