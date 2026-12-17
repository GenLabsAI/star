# Paseo for Star

Drives Star from the browser with [Paseo](https://github.com/getpaseo/paseo),
using its own web client. There is no bridge and no custom protocol code here:
Paseo's daemon serves the web UI from the same HTTP server that carries its API
and WebSocket, so the page connects back to its own origin.

## How it fits together

```
browser (Paseo web UI) --ws /ws--> paseo daemon --stdio ACP--> `star acp`
   served by the daemon            spawns the provider      coder/acp-go-sdk
                                  from config.json
```

The provider is the same entry the desktop app reads:

```json
{"agents": {"providers": {"star": {"extends": "acp", "label": "Star", "command": ["/path/to/star", "acp"]}}}}
```

The command is absolute whenever the launcher is next to the core (the
launcher writes it that way), so Paseo can spawn Star from an environment
whose PATH does not carry the install directory. A checkout with no launcher
beside it falls back to `star`, which then has to be on PATH.

- `internal/acp/` — Star's ACP server (`star acp`).
- `clients/star-desktop/` — the wiring and what it does.

## Run

```sh
# 1. Paseo's CLI and a Star binary
npm install -g @getpaseo/cli
go build -o /tmp/star-acp . && export STAR_BIN=/tmp/star-acp

# 2. Daemon + web UI on http://localhost:6767/
cd demo/star-desktop && ./run.sh
```

`PASEO_HOME` defaults to `demo/star-desktop/.paseo`, so the demo never touches
your real `~/.paseo`. `PORT` (default 6767) and `PASEO_LISTEN` (default
`127.0.0.1:<port>`) move it.

Open the page and start a Star agent: there is no auth step, since Star is a
local process the daemon spawned. Working directory is the daemon's, so run the
daemon where you want Star to work.

Live agent turns need an LLM provider configured in Star, same as the TUI:
without one, prompts come back with `agent is not configured: no LLM provider is
set up`, while sessions, modes and auth all work.

## Reaching the daemon from another device

Paseo's daemon listens on loopback by default. Binding it elsewhere means
anyone who can reach the address can use your agents, so set a password first:

```sh
paseo daemon set-password
PASEO_LISTEN=0.0.0.0:6767 ./run.sh
```

For HTTPS, keep the daemon on loopback and put a reverse proxy or a tunnel in
front of it (Nginx, Caddy, `cloudflared`); Paseo's self-hosting guide has the
proxy settings that keep the WebSocket upgrade and `X-Forwarded-Proto` intact.

## Verified working (2026-12-06, Paseo 0.19.3, Star v0.1.187)

Checked with the released Linux launcher, installed outside `~/bin` and not on
PATH, against a scratch `PASEO_HOME`:

- `star desktop` wrote `"command": ["/tmp/rel/star-linux-amd64/star", "acp"]`:
  an absolute path, so Paseo never needs PATH or a setup step.
- `paseo provider ls` listed `star  Star  available  Enabled  default  Ask, Code`
  next to Paseo's own providers, and `paseo provider diagnostic star` reported
  `ACP spawn: ok (6ms)`, `ACP initialize: ok (88ms)`,
  `ACP session/new: ok (24ms; models=1; modes=2)`, `ACP cleanup: ok (27ms)`
  and `Status: Ready`: no auth step.
- In the web client, a new workspace on `star` ran a real turn: Paseo spawned
  `star acp`, Star's `bash` tool ran on the daemon's host, and the answer
  streamed back into the conversation (`Ran 1 command`, `Worked for 2s`).
- `paseo run --provider star --cwd <dir> "..."` completed the same way from
  the CLI, and `paseo logs <id>` showed the shell call and its output.

![Star answering in Paseo's web client](media/star-in-paseo.png)

[`media/star-paseo-demo.mp4`](media/star-paseo-demo.mp4) records the whole
flow, and [`media/star-provider-picker.png`](media/star-provider-picker.png)
shows the client's model picker listing Star and the model Star advertises
over ACP.

The turn above ran against a local OpenAI-compatible endpoint instead of a
hosted model, and the sandbox has no display, so the desktop window itself was
not opened: the client shown is the web UI served by the same daemon and the
same provider entry. Any provider configured in Star works the same way.
