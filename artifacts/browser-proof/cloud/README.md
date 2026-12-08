# Cloud proof: a screenshot taken on a Deca runner, drawn on the laptop

The part issue #31 was waiting for: on a **real Deca cloud runner** the agent
opens a page with a browser, takes the screenshot **there**, and that picture
arrives on this machine and is **drawn in the transcript** as a collapsed image
block. Space expands it, and `o` writes the full-resolution file and reports
where it is.

- **Frames** (1700×1000, from Star's own pty): [`frames/`](frames/)
- **Recording:** [`browser-cloud.gif`](browser-cloud.gif) (short, 1020×600) and
  the source [`browser-cloud.cast`](browser-cloud.cast) (asciicast v2, 170×50)
- **The picture the runner captured:** [`cloud-shot.png`](cloud-shot.png),
  1280×577, 23,628 bytes, decoded from the image block Star stored on the tool
  result
- **What the agent did:** [`tool-calls-cloud.txt`](tool-calls-cloud.txt)
- **Timing:** [`turn-moments.json`](turn-moments.json), [`run.log`](run.log)
- **Harness:** [`run-cloud-proof.sh`](run-cloud-proof.sh),
  [`record-cloud.py`](record-cloud.py), [`render-cast.py`](render-cast.py)

## The run

| | |
| --- | --- |
| Date | 2026-12-08 23:50 UTC |
| Runner | a GitHub Actions job dispatched by the Deca API (`acp-session.yml` in `GenLabsAI/opencode-action-harness`) |
| Cloud agent's tools | the sealed bridge's set, including `browser` (agent-browser + Chrome on the runner) |
| Model | `deca-2.5-mini` via `https://api.genlabs.dev/deca/v1`, real inference |
| Prompt → screenshot in Star's store | 8.2 s → 80.0 s |
| Turn | 1 m 13 s (the TUI's own footer) |

The prompt was typed into the normal composer after `/cloud`: write
`/tmp/cloud-demo.html`, serve it with `python3 -m http.server 8000`, navigate a
real browser to it, take a screenshot, describe the picture and end with
`CLOUD-SHOT-DONE`.

The agent did that on the runner: its screenshot lives at
`/tmp/agent-workspace/screenshots/shot-20261208-235023-474.png` — a path that
exists on the runner, not on this laptop. The bridge returned the PNG as an
ACP image content block beside the tool's text; Star kept it on the tool result
and drew it.

## What the frames show

1. [`frames/01-cloud-screenshot-collapsed.png`](frames/01-cloud-screenshot-collapsed.png)
   — end of the cloud turn. `CLOUD` in the status bar, `deca-2.5-mini via
   Deca`, the sidebar, and `▶ image screenshot.png · 1280x577 · space to
   expand · o to open` above a 32-column thumbnail. The model's closing
   sentence ends `CLOUD-SHOT-DONE`.
2. [`frames/02-image-opened.png`](frames/02-image-opened.png)
   — the block selected, after `o`. The notice line says `no browser to open;
   the image is at /tmp/star-images-3795000907/star-image-700009400.png`.
   That file is 23,628 bytes and byte-identical (SHA-256 `c2f71faaf6c18b4d…`)
   to the PNG in the tool result.
3. [`frames/03-image-expanded.png`](frames/03-image-expanded.png)
   — after space: `▼ … space to collapse`, and the full drawing of the page
   (heading, timestamp line, three coloured boxes).

## What is real

- **The runner is real.** Star created the cloud session through the API and
  the relay paired it with a GitHub Actions job; the sealed bridge ran there.
  The screenshot path in the tool text is the runner's workspace.
- **The browser is real and in the cloud.** agent-browser with Chrome,
  installed by the workflow; the page came from the runner's own loopback.
  `cloud-shot.png` is the capture, byte for byte.
- **The model is real.** `deca-2.5-mini`; the calls in
  `tool-calls-cloud.txt` are what it chose.
- **The route is real ACP.** The bridge sends a `tool_call_update` whose
  content is a text block plus an image block. `internal/cloud/runner.go`
  claims that image and puts its bytes on `message.ToolResult{Data, MIMEType}`,
  so the laptop draws it and does not also link it at the end of the turn.
- **The TUI draws it.** `internal/ui/chat/browser.go` uses the same
  `imageBlock` as a `view` of a PNG: colour half-block cells, a 7-row
  thumbnail when collapsed, space to expand, `o` to open the original. The
  transcript is the TUI's own pty output at 170×50 with `COLORTERM=truecolor`.

## What is stubbed or unproven

- **Nothing in the chain is stubbed.** There is no scripted model and no
  faked screenshot. The only automation is the input: `record-cloud.py` types
  `/cloud`, the prompt and the keys into a real pty, at fixed intervals.
- **`o` had no browser to open on this VM** (no `xdg-open`). The frame shows
  the honest fallback and the file path; the file was written and matches.
- **The prompt is prescribed** to keep one clean run; a vague request has not
  been watched end to end on a runner.
- **The picture is cells, not graphics.** The layout and colours are clear,
  the heading is readable; body text inside the screenshot is not.
- **The cloud workspace had no repo** (no git origin); the browser and image
  paths do not depend on it.
- **One screenshot per turn.** The renderer handles any number.

## Harness state

`GenLabsAI/opencode-action-harness` `main` is `be99196`; its `5e348b0`
registers the `browser` tool in the sealed ACP bridge (`browser.py`, wired in
`acp_bridge.py`), and the sealed payload `sealed/payload.tar.seal` is
`e54dfbef…` (SHA-256 `e54dfbeff04b409885ec7582e0c283ecbaa45192e1293e9c8a57d8028dca41ae`).
No harness change was needed for this run.
