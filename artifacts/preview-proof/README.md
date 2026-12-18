# Cloud previews: proof

Star in cloud mode, a real GitHub Actions runner, the live preview edge at
`api.genlabs.dev`. No tunnel is named by the user and no command is typed by
the user: they ask for something viewable and the link arrives in the thread.

## What is live

- **Edge (already deployed):** `POST /deca/v1/preview/session` with only a key
  answers `400 {"error":"relay_session_id is required on this edge"}`, which is
  the deployed edge refusing a preview with no runner behind it. An unknown
  capability answers 404.
- **Runner (deployed):** `GenLabsAI/opencode-action-harness` `main` at
  `2e7e97d`. The sealed payload publishes every loopback listener through the
  edge and proxies `/p/<token>` frames to it over the runner websocket.
- **One line added there:** the publisher filed previews under the runner's
  relay session, but the thread polls with the chat session id the dispatcher
  already passes as `state_key`. The workflow now exports
  `DECA_AGENT_CHAT_SESSION_ID`, so a published URL is one the thread can find.

## What a run looks like

`terminal-live.png` — the real Star TUI (140x55, tmux) after the ask *"Build me
a little pomodoro timer page and show me what it looks like."*: the thread has
`Preview is open on port 4173`, the full URL on its own line, and the sentence
that says when it ends. The `CLOUD` badge is lit.

`browser-live.png` — that exact URL opened in a browser from outside the
machine: `25:00 — Pomodoro`.

`terminal-first-run.png` — an earlier run of the same flow where the agent
restarted its server twice. The thread shows the first URL, then
`Preview on port 4173 has ended` with the plain sentence that the link no
longer works, then the new URL it published by itself. The two
browser-debugging ports in that frame (`agent-browser-l`, `chrome`) are hidden
by the code that landed after the capture; `internal/cloud` now revokes them
instead of offering a link to a browser's remote-debugging port.

## How it was checked

1. `curl -X POST https://api.genlabs.dev/deca/v1/preview/session` with no body
   and a user key -> 400 "relay_session_id is required on this edge".
2. A script created a real cloud ACP session, drove a real page onto port 4173,
   then read `GET /deca/v1/preview/session?chat_session_id=...` and fetched the
   returned URL: `200` and the page the agent wrote.
3. The TUI in a pty: `/cloud`, then the ask. The line appeared without any
   further instruction.
4. Quit and `star --continue`: the link was still in the thread, checked
   against the edge, and shown as open while it answered.
5. `DELETE /deca/v1/preview/session?chat_session_id=...` (the same call the UI
   makes), then `star --continue`: every stored link now reads
   `Preview on port <n> has ended` and says the link no longer works.

## What this does not cover

- The runner publishes every loopback listener, including a browser's
  debugging port. Star hides and revokes those, but the harness should stop
  publishing them.
- One edge process per session, as in `PREVIEW_RELAY.md`: no web socket
  upgrade through a preview (no Vite HMR), HTTP request/response only.

## Fresh live proof on current main (2026-12-18)

`live_check.py` drives the rebuilt `bin/star-preview` (branch
`feat/cloud-previews-main`, on current `main`) in a real 140x55 PTY against
the live API. It turns cloud mode on with `/cloud`, asks for a tiny page and a
background server on port 4173, and waits for the thread to show the link.
Then it fetches that link with no credential.

Output (`live-run/`):

```
cloud mode on
preview prompt submitted
preview line appeared: https://api.genlabs.dev/p/E6CWQ-PDnVVZMtjcI4yGH-rF7B30q3xghH-Rc_RdgLA/
preview URL without credential: HTTP 200, 13 bytes, has PREVIEW-OK-42: True
```

The screenshot text is in `live-run/preview-live.txt`, the result in
`live-run/preview-live.json`, and the served page copy in
`live-run/served-preview-live.html`.
