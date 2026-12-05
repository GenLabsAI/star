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
- `clients/paseo-star/` — the wiring and what it does.

## Run

```sh
# 1. Paseo's CLI and a Star binary
npm install -g @getpaseo/cli
go build -o /tmp/star-acp . && export STAR_BIN=/tmp/star-acp

# 2. Daemon + web UI on http://localhost:6767/
cd demo/paseo-star && ./run.sh
```

`PASEO_HOME` defaults to `demo/paseo-star/.paseo`, so the demo never touches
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

## Verified working (2026-12-05, Paseo 0.19.1)

- `paseo daemon run` served the web UI at `http://127.0.0.1:6767/` (200) with
  the Star provider configured as above.
- `paseo provider diagnostic star` reported `ACP spawn: ok (11ms)`,
  `ACP initialize: ok (409ms)` and `ACP session/new: ok (9ms; modes=2)`, with
  the command naming an absolute path that is not on PATH: no auth step, no
  PATH setup.
- `paseo provider ls` listed `star` next to Paseo's own providers.
