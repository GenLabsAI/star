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


---

# Earlier preview publisher proof

# Preview proof

Preview hosting for cloud machines: anything the agent starts listening
on inside the environment becomes a shareable URL, and the URL dies with
the environment.

**This is a local proof, not a cloud proof.** There are no `DECA_*`
credentials in the environment that produced it, so no turn could run on
a real cloud machine. What is here is the real implementation running
against a real local process and a real HTTP proxy. Read
"What this does not show" before judging it.

## What was built

Star side (this repo):

- `internal/preview` — the preview model, URL validation and the
  per-session registry the UI reads.
- `internal/preview/edge` — the edge: capability URLs, the reverse
  proxy, revocation, per-session teardown and a TTL. This is the
  reference for the route production must serve at
  `/deca/v1/preview/session` next to the existing session routes.
- `internal/preview/publisher` — the environment side. It watches the
  workspace's listening sockets (`internal/ports`, the library kept when
  the `star ports` command was deleted) and publishes each new port with
  no agent action. When the listener goes away it revokes the URL, and
  on shutdown it revokes everything it published.
- `internal/cloud/previews.go` — the client Star uses to list and revoke
  previews on the edge (`/deca/v1/preview/session`).
- TUI: `Open Preview` and `Stop Previews` in the command palette, a
  preview count next to the CLOUD badge, and a status line when a new
  URL appears (`internal/ui/model/previews.go`). No new `star`
  subcommand.
- `tools/previewedge` — runs the reference edge and the publisher
  locally. It is a development binary, not part of the product surface.

## Decisions

- **Many ports at once.** Every listener in the workspace is published;
  one URL per port. Nothing is serially exposed.
- **No agent action.** The agent starts a server the way it always does.
  Publishing watches the socket table, so there is no tool call, no
  subcommand and nothing to remember.
- **Authentication is the URL.** Each preview path carries a 256-bit
  random capability token, scoped to one port and one session. Control
  calls need the platform bearer token; the public path needs only the
  token, which is what makes the URL shareable. The proxy only ever
  connects to `127.0.0.1:<the one port>` and strips the caller's
  `Authorization` header, so a preview can never hand the platform
  credential to the app. There is no sign-in on the public path: anyone
  with the link can open the app, by design. If ccocks wants stronger
  than that (per-viewer sign-in, domain allowlists), that is a product
  decision that changes this part and nothing else.
- **Teardown.** Three independent ends: the port closing revokes at
  once (publisher), the session ending revokes all of its previews
  (edge), and the environment being disposed kills the edge process, so
  the URL stops resolving. The TTL (12h) is the backstop if all three
  fail.

## What the recording shows

`preview-proof.gif` (720×720, three frames):

1. Real captured output from `run-demo.sh`: the app is listening, the
   environment published port 18411 with no agent action, the URL, and
   `HTTP 200` from `curl` through the edge.
2. The exact body the preview URL served, rendered in a browser.
3. The teardown: `HTTP 404` once the app exits, and `curl: (7)` once the
   environment (the edge) is gone.

The frames are browser renderings of captured output, not a screen
recording: this container has no usable browser (Chromium is missing
system libraries and there is no root to install them), and the chat's
preview tunnel requires its own sign-in. Frame 1's text is copied
verbatim from `captures/transcript.txt`; frame 2 is
`captures/served-app.html`, the bytes `curl` fetched through the URL;
frame 3's statuses are the real `curl` results.

Raw evidence:

- `captures/transcript.txt` — the full run, commands and output.
- `captures/edge.log` — the edge's own log (publish, revoke).
- `captures/served-app.html` — what the URL served.
- `captures/served-headers.txt` — the 401 from the Freebuff tunnel when
  it was tried as a public edge, kept so nobody repeats that mistake.

## What this does not show

- **No cloud machine.** No TUI preview line, no cloud session, no live
  `DECA` turn. Those need credentials this environment does not have.
- **No public edge.** The production route (`/deca/v1/preview/session`)
  does not exist in GenlabsAPI yet, and nothing was deployed. The URL in
  the proof is `http://127.0.0.1:18099/...`.
- **No harness publisher.** `internal/preview/publisher` is the code the
  harness would run inside the sandbox; it was run here on the host
  watching a local workspace, not inside an orb.
- **No mobile/browser matrix, no websockets tested** (the proxy is
  `httputil.ReverseProxy`, which handles upgrades, but the demo app is
  plain HTTP).

## Reproduce

```sh
bash artifacts/preview-proof/run-demo.sh
```

It builds the reference edge, starts the demo app, waits for the
publisher to mint a URL, fetches it, kills the app, shows the 404, then
kills the edge and shows the connection failure. Exit status 0 when the
whole sequence holds.
