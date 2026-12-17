# Live cloud browser run (PR #94)

A real cloud turn on a Deca runner, driven by Star built from
`feat/cloud-browser-main` at `8d0f72f86` (the MCP forwarding commit).

- Date: 2026-12-17 23:34 UTC
- Model: `deca-2.5-mini` via `https://api.genlabs.dev/deca/v1` (real inference)
- Runner: Deca cloud ACP job created by `star-core` through
  `DECA_API_KEY` and `api.genlabs.dev`
- Prompt: write a small page, serve it on the runner's loopback, open it
  with the browser tool, take a screenshot, and describe it.

## What happened

Star sent `/cloud` and the prompt through its normal TUI. The cloud agent
wrote `/tmp/cloud-demo.html`, served it with `python3 -m http.server 8000`,
called the `browser` tool with `{"action":"navigate","url":"http://127.0.0.1:8000/cloud-demo.html"}`,
then called `{"action":"screenshot"}`. The screenshot returned as an image
block and was stored on the tool result: `cloud-browser-shot.png`, 1280x577,
21,616 bytes.

The full message store is in `messages.json`; the tool calls and timing are
in `run.log`. The cloud agent ended with `CLOUD-SHOT-DONE`.

## Note on the forwarded MCP entry

The sealed ACP bridge on the runner currently ignores the `mcpServers` list
in `session/new` and registers its own `browser` tool (`browser.py` in
`GenLabsAI/opencode-action-harness`, commit `5e348b0`). This live run proves
cloud browser use end to end on the current runner. The Star change itself
(forwards `agent-browser mcp --tools core` as MCP server `browser` in
`session/new`, unless `disabled_tools` disables `browser` or the user already
has a `browser` server) is covered by the focused relay test
`TestCloudSessionNewForwardsBrowserMCPServer`.
