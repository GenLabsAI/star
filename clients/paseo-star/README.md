# Star Desktop

Star's GUI is [Paseo](https://github.com/getpaseo/paseo): a desktop app, a
mobile app, and a web UI that the daemon serves. Star drives all of them as
one **ACP provider**, the same way Paseo drives Claude Code, Codex or Copilot.

There is no Star-specific app to build, no fork to maintain and no patches.
Paseo already runs any [Agent Client Protocol](https://agentclientprotocol.com/)
agent, and `star acp` speaks ACP over stdio.

## What is wired

One entry in Paseo's config (`$PASEO_HOME/config.json`, default
`~/.paseo/config.json`):

```json
{
  "agents": {
    "providers": {
      "star": {
        "extends": "acp",
        "label": "Star",
        "command": ["star", "acp"]
      }
    }
  }
}
```

`star paseo` writes it, merging into whatever is already there: other
providers, the daemon settings and the `features.webUi` flag all survive.
`star paseo --check` exits non-zero unless it is wired, and
`star paseo --print` shows the entry without writing anything.

## Both clients, one entry

The desktop app and the web UI are two faces of the same daemon, and each
reads providers from that one config:

| Client | How it reaches Star |
| ------ | ------------------ |
| Desktop app | Bundles and supervises its own daemon, which spawns `star acp` |
| Web UI | The daemon serves it at `http://localhost:6767/`; same daemon, same provider |

So there is nothing to wire twice: a provider added for one shows up in the
other.

## How users get it

End users never build this. They download the `star` launcher for their OS
from a GitHub release, put it on PATH, and run `star`. On first run the
launcher:

1. silently installs the latest Paseo desktop app per-user (no admin),
2. runs `star paseo` to register Star as a provider,
3. adds a Start Menu entry on Windows (silent installs skip it).

Everything happens in the background on `~/bin/desktop.log`, so the terminal
stays with the Star TUI.

## Requirements

- The **Star CLI on PATH**. Paseo spawns `star acp` through your login shell,
  so without it the agent reports "Failed to spawn agent".
- Paseo's desktop app from its own [releases](https://github.com/getpaseo/paseo/releases),
  or the CLI: `npm install -g @getpaseo/cli && paseo`.

## Run the web UI by hand

```sh
paseo daemon config set features.webUi.enabled true
paseo daemon start
# http://localhost:6767/
```

The page is served from the same origin as the API and its WebSocket, so it
connects back to that daemon by itself. See `demo/paseo-star/` for a
Star-scoped setup.

## No auth step

Star advertises no auth methods: Paseo spawned it as a local process, so a
new session opens straight away. (The old "Local" method only toggled a
flag: there was never a credential behind it, and it was dropped. Star
Cloud login is separate, in the CLI, not part of ACP.)

What Star does need is an LLM provider of its own (see the main README);
without one, prompts come back with "agent is not configured".

## Releases

Nothing here is built by this repo's pipeline: installers come from Paseo's
own releases, and the Star side is only the `star paseo` command.

## Troubleshooting

- **No Star in Paseo's provider list.** Run `star paseo`, then restart the
  app (or `paseo daemon reload`).
- **"Failed to spawn agent".** `star` is not on the PATH Paseo's shell sees;
  install the CLI and restart the app.
- **`star paseo` says the config is not valid JSON.** Paseo's config is
  shared state, so the command refuses to rewrite a file it cannot read.
  Fix or move the file, then run it again.
- **The desktop app never appears.** Check `~/bin/desktop.log`.
