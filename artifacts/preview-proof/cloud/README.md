# Cloud preview proof: a real cloud machine, a real URL, a real teardown

Recording: [`preview-proof-cloud.gif`](preview-proof-cloud.gif) — seven frames, all
of them captures from this run (TUI screens rendered from the pty stream, browser
frames from the cloud browser). Run log: [`run7/`](run7/).

Date: 2026-12-07, 00:48–00:59 UTC. Model: `deca-2.6-mini`, nothing else.

## What happened, in order

| Step | Evidence |
|---|---|
| `/cloud` in the real TUI, opening a cloud chat session | `run7/screen-01-boot.txt`, `run7/screen-02-cloud-mode.txt` |
| First turn on the cloud machine answered by the model (21s, Deca) | `run7/screen-03-turn-started.txt`, `run7/screen-04-first-turn-done.txt` |
| The agent, inside the machine, started a listener: `python3 -m http.server 18411` | `run7/screen-05-setup-sent.txt` |
| It built and ran `tools/previewedge` there and a real `cloudflared` tunnel came up | `run7/screen-06-tunnel-up.txt` |
| The machine minted a capability URL for that port | `run7/screen-07-preview-minted.txt` |
| The URL, fetched from outside the machine, returned the app (HTTP 200, 1037 bytes, `host runnervm5g69j`, `port 18411`) | `teardown.txt` line 2, `run7/browser-live.png` |
| An unknown token on the same edge returned 404 | verified live, see "Capability token" below |
| The TUI's own poll of the preview route reported it: `Preview ready on 18411: https://…/p/…/`, count `1` beside the CLOUD badge | `run7/transcript.txt` (search `Preview ready on`), `run7/screen-08-final.txt` |
| Environment disposed, `DELETE /deca/v1/terminal/session/<id>` → HTTP 200 at 00:58:39Z | `teardown.txt` line 3 |
| The same URL: 200 at +8s, then HTTP 530 at +16s | `teardown.txt` lines 4–5 |
| Same URL in the browser after that: Cloudflare Error 1033, "unable to resolve it", 00:59:00 UTC | `run7/browser-dead.png` |

The cloud session was created by `star` against
`https://api.genlabs.dev/deca/v1/cloud/acp/session`; the "machine" is the GitHub
Actions runner the harness starts, which is why the app reports `runnervm5g69j`.

## What is real and what is substituted

Real: the cloud session, the ACP relay, the model, the shell inside the machine,
the process the agent started there, the capability URL, the edge that mints and
enforces it (`tools/previewedge`), the TUI's preview poll and status line, the
dispose call, and the URL dying.

Substituted, for this recording only:

1. **The edge runs inside the machine, not in GenlabsAPI.** The route
   `/deca/v1/preview/session` does not exist on `api.genlabs.dev` yet (404; the
   port is on branch `feat/preview-edge` of `GenLabsAI/GenlabsAPI`, commit
   `88bbbc9f`, 11 tests, not deployed — see [Server side](#server-side)). So the
   reference edge from `internal/preview/edge` is started in the machine by
   `orb-preview.sh`, and a `cloudflared` quick tunnel makes it reachable, because
   a runner has no inbound ports.
2. **The TUI polled a loopback forwarder, not the platform.** `forward.py`
   listens on `127.0.0.1:18100` for the request shape Star really sends
   (`GET /deca/v1/preview/session?chat_session_id=…` with the platform bearer
   token) and forwards it through the tunnel to the edge's own route, adding the
   edge token. The contract is the ported one; only the transport hop is local.
   `PreviewAPIBaseURL()` (`DECA_PREVIEW_API_BASE_URL`) is the seam that points the
   client at it, and its default is the agent API base, so production sets
   nothing.

Neither substitution changes what the TUI does or what the URL is: both see the
same JSON from the same handler.

## Capability token

The URL is the credential: `/p/<256-bit token>/`. On this run the same edge
answered `404` for `/p/not-a-token/` while serving the minted one, and the whole
path went dead with the environment. The app behind it is a static page that
prints the host, port and time, so the recording proves the proxy reached *that
machine's* listener rather than something local.

## Reproduce

Prerequisites: `DECA_API_KEY`, `DECA_SESSION_ID`, `DECA_MODEL=deca-2.6-mini`,
`DECA_MODEL_API_KEY` (same value as `DECA_API_KEY`) and
`DECA_MODEL_BASE_URL=https://api.genlabs.dev/deca/v1` in the environment — this
tree must never contain them. `star` must be built (`go build -o bin/star-core ./cmd/star`).

```sh
set -a; . ./.env.local; set +a
PREVIEW_EDGE_TOKEN="$(openssl rand -hex 16)"   # in-memory only, never a file
export PREVIEW_EDGE_TOKEN
/tmp/pv/bin/python artifacts/preview-proof/cloud/forward.py &   # loopback stand-in for the platform route
/tmp/pv/bin/python artifacts/preview-proof/cloud/drive_cloud_tui.py bin/star-core artifacts/preview-proof/cloud/run8 1500
```

The rig runs the TUI in `/tmp` (a project `crush.json` anywhere above the working
directory outranks the global config and breaks provider selection), types
`/cloud`, sends one turn, reads the cloud session id from
`star-core session list --json`, and asks the agent to run
`orb-preview.sh` detached (`setsid`, so a tool call timing out cannot take the
daemons with it — the first attempt did exactly that). When the transcript shows
a `trycloudflare` URL it writes the host to `/tmp/preview-proof-tunnel`, which is
what the forwarder proxies to. `build-gif.py` renders the frames.

Typing is not usable for the setup command: the composer consumes `/` as a
palette key, so the rig inserts text with bracketed paste, which is also what a
person pasting a command gets.

## Server side

`GenLabsAI/GenlabsAPI`, branch `feat/preview-edge`, commit `88bbbc9f`:
`endpoints/deca/v2_5_ultra_api/routes/preview_routes.py` (the
`/deca/v1/preview/session` GET/DELETE contract, token minting, per-session
registry, revocation), `preview_store.py`, plus `tests/test_preview_routes.py`
(11 tests, `pytest tests/test_preview_routes.py -q` green). `main` untouched,
nothing deployed.

Still needed before the real thing serves this without the tunnel:

1. A data path from the API process to the machine's port. The API host cannot
   reach a runner's `127.0.0.1:<port>`, so either the relay carries HTTP frames
   for the preview path, or the machine registers its edge (tunnel URL or relay
   socket) and the API proxies to that. `PREVIEW_TARGET_HOST` makes the target
   configurable for whichever lands.
2. The publisher in the harness image (`internal/preview/publisher`), so the
   listener is published by the machine without an agent being told to run a
   script.
3. Deploy the route (not authorized in this task) and point
   `DECA_PREVIEW_API_BASE_URL` at it only if it is hosted separately from the
   agent API — otherwise leave it unset.

## Hygiene

Session ids are `<session-id>` in every committed capture (`redact.py`), and the
material was swept for the values of `DECA_API_KEY`, `DECA_SESSION_ID`,
`GITHUB_TOKEN` and `SEAL_KEY`: none appear. The capability URL and the tunnel
host in the captures are dead — the environment they pointed at was disposed at
00:58:39Z.
