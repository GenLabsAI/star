# End to end: the agent, the preview, and the conversation

Recording: [`run/preview-e2e.mp4`](run/preview-e2e.mp4) (1:34, H.264) and
[`run/preview-e2e.gif`](run/preview-e2e.gif). Stills in `run/stills/`.

A real Star TUI in a real pty (170x45, `TERM=xterm-256color`,
`COLORTERM=truecolor`), a real cloud session on a real runner, the model
`deca-2.6-mini` only, and the whole user path:

| Time | What happens |
|---|---|
| 0:00 | Star opens on a cloud session (`/cloud`, `CLOUD` in the status bar) |
| 0:05 | Caption: the one setup step (the edge and publisher start inside the machine) happens here |
| 0:20 | The user asks: *"Now build me a small page and serve it so I can look at it…"* |
| 0:20–0:58 | The agent writes `index.html`, serves it on port 18411 in the background, reads the log, and reports |
| 0:58 | **The chat says it**: "Preview is open on port 18411", the full URL on its own line, and "It stays up while this session runs, and it goes away when the session ends" (`stills/06-announced.png`) |
| 1:03 | The URL opened in a browser: the page the agent wrote, served from the machine (`run/browser-live.png`) |
| 1:18 | Session disposed; the same URL is HTTP 502 (`run/teardown.txt`) |
| 1:30 | The same URL in the browser: Cloudflare Error 1033 (`run/browser-dead.png`) |

## The change this recording is about

Before this, a published preview only appeared as a status line and a
count beside the `CLOUD` badge. Now, when the poll sees a new preview,
the TUI appends an assistant message to the conversation with the URL and
says it dies with the session: `announcePreview` in
[`internal/ui/model/previews.go`](../../../internal/ui/model/previews.go).

It is rendered through the normal assistant path, so it looks like the
model speaking, but it is built locally and never enters the transcript
the model sees: the view reports what the environment did, the model is
not told things it did not observe. The URL is plain text on its own
line — a markdown link renders as its label plus its destination, and a
long capability URL shares the line badly with a label in front of it.

The agent also says the URL itself in this run, because the prompt asked
it to read `/tmp/e2e.log`; that is the model talking, not the TUI.

## What is real, what is substituted

Real: the cloud session and its runner, the ACP relay, the model, the
shell, the page the agent wrote, the listener, the edge that mints and
enforces the capability URL (`internal/preview/edge` +
`internal/preview/publisher`, built from this branch by
[`orb-e2e.sh`](orb-e2e.sh)), the URL, the browser, the dispose call, and
the URL dying.

Substituted, for the recording only:

1. **The edge runs inside the machine.** `/deca/v1/preview/session` is
   ported to GenlabsAPI on branch `feat/preview-edge` but not deployed, and
   the API host cannot reach a runner's port, so `orb-e2e.sh` starts the
   reference edge in the machine and puts a `cloudflared` quick tunnel in
   front of it (a runner has no inbound address). In the shipped product
   the edge is the deployed route and the publisher ships in the harness
   image; the agent then just starts a server.
2. **The TUI polls a loopback forwarder.** `../cloud/forward.py` speaks
   the real request shape (`GET /deca/v1/preview/session?chat_session_id=…`)
   and relays it through the tunnel with the edge's token. The contract is
   the ported one; only the transport hop is local. `DECA_PREVIEW_API_BASE_URL`
   is the seam, and production leaves it unset.

In this run the tunnel's first attempt stalled, the agent relaunched the
tunnel and edge itself, and the recording shows that: it is the reason the
setup caption covers that stretch.

The page shows `Host: (load failed)` because the page's own script tries
to fetch something the browser sandbox blocks. The page itself is served
through the capability URL — `curl` on the same URL returned 200 and the
HTML body, recorded in `run/teardown.txt`.

## Reproduce

```sh
set -a; . ./.env.local; set +a          # DECA_API_KEY, DECA_API_BASE etc.
go build -o bin/star-core ./main.go
TOKEN="proof-edge-$(openssl rand -hex 8)"; echo "$TOKEN" > /tmp/preview-edge-token
PREVIEW_EDGE_TOKEN="$TOKEN" python3 artifacts/preview-proof/cloud/forward.py &
PREVIEW_EDGE_TOKEN="$TOKEN" python3 artifacts/preview-proof/e2e/drive_e2e.py \
  bin/star-core artifacts/preview-proof/e2e/run 1800
# when run/stills/06-announced.png appears: open run/url.txt, screenshot it,
# dispose the session, then `touch /tmp/e2e-stop`
python3 artifacts/preview-proof/e2e/render_e2e.py artifacts/preview-proof/e2e/run
```

`drive_e2e.py` keeps one pyte screen fed from the pty and renders it every
0.35s with the real SGR attributes (`frames.py`), so every terminal frame
in the video is the TUI's own render, colours included. `render_e2e.py`
drops identical frames, cuts the setup stretch to a caption, and holds the
announcement frame long enough to read.

Only one forwarder may listen on 18100: a stale one from an earlier run
holds the port with its old edge token and every poll comes back 401.

## Hygiene

The session id is in `run/00-config.txt` and the driver log only; nothing
in this directory contains `DECA_API_KEY`, `GITHUB_TOKEN` or `SEAL_KEY`.
The URL and the tunnel host are dead: the environment they pointed at was
disposed at 00:10:30Z.
