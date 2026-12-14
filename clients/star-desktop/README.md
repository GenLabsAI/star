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
        "command": ["/home/you/bin/star", "acp"]
      }
    }
  }
}
```

The launcher writes it on every launch, before it touches the network, so
there is no setup command to run and no provider to add by hand. `command`
names the launcher by its absolute path, so Paseo can spawn Star even when
the environment it starts from does not carry the install directory on PATH
(the Finder and the Start Menu do not read a shell profile). The launcher
also passes its own path along, so this works for a launcher installed
anywhere, not just in `~/bin`; a core run with no launcher information (a
checkout, `go run`) falls back to `star`, but it never replaces an entry
that already names a real file.

`star desktop` still writes the entry for a Paseo home the launcher does not
manage, merging into whatever is already there: other providers, the daemon
settings and the `features.webUi` flag all survive. `star paseo --check`
exits non-zero unless it is wired, and `star paseo --print` shows the entry
without writing anything.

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
from a GitHub release and run it from wherever they put it. On first run the
launcher:

1. wires Star into Paseo's config (it runs before every network step,
   and hands the core the launcher's absolute path),
2. silently installs the latest Paseo desktop app per-user (no admin),
3. adds a Start Menu entry on Windows (silent installs skip it).

Every later `star` launch repeats the wiring, so a config Paseo rewrote, or
an install that moved, is repaired without the user doing anything. The same
launch also replaces an older desktop app with the latest Paseo release, in
step with the core update, and prints one line saying what it did or why it
could not. `star --auto-update off` stops both updates and stays off across
restarts.

Everything happens in the background on `~/bin/desktop.log`, so the terminal
stays with the Star TUI.

## Requirements

- A **Star install on disk**. The provider entry names the launcher by its
  absolute path, so it does not have to be on PATH; Paseo spawns that path
  directly. Install the launcher wherever you like and run it once.
- Paseo's desktop app from its own [releases](https://github.com/getpaseo/paseo/releases),
  or the CLI: `npm install -g @getpaseo/cli && paseo`.

## Run the web UI by hand

```sh
paseo daemon config set features.webUi.enabled true
paseo daemon start
# http://localhost:6767/
```

The page is served from the same origin as the API and its WebSocket, so it
connects back to that daemon by itself. See `demo/star-desktop/` for a
Star-scoped setup.

## No auth step

Star advertises no auth methods: Paseo spawned it as a local process, so a
new session opens straight away. (The old "Local" method only toggled a
flag: there was never a credential behind it, and it was dropped. Star
Cloud login is separate, in the CLI, not part of ACP.)

What Star does need is an LLM provider of its own (see the main README);
without one, prompts come back with "agent is not configured".

## Releases

This repo's release pipeline builds Star Desktop on every push to `main`, from
the pinned upstream tree plus `patches/`, and attaches the installers to the
same release as the launcher and core:

- `Star-Desktop-Setup-<version>-x64.exe` and `-arm64.exe` (Windows NSIS)
- `Star-Desktop-<version>-arm64.dmg` and `-x64.dmg` (macOS)
- `Star-Desktop-<version>-x86_64.AppImage` and `-amd64.deb` (Linux)

Every asset is listed in the release's `checksums.txt`. The launcher downloads
the one for its platform and version, checks the hash, and installs it
silently. The installers are unsigned for now, so Windows can show a SmartScreen
publisher warning and macOS needs a right-click Open the first time. A platform
whose build failed is named in `Star-Desktop-<version>-build-status.txt` on the
release instead of being dropped silently.

## Troubleshooting

- **No Star in Paseo's provider list.** Paseo was already open before Star
  wired itself in: reopen the app (or `paseo reload`). To wire it without
  reopening, run `star desktop`.
- **"Failed to spawn agent".** The launcher moved after the entry was
  written: run `star` once to rewrite its path, then reopen Paseo.
- **`star desktop` says the config is not valid JSON.** Paseo's config is
  shared state, so the command refuses to rewrite a file it cannot read.
  Fix or move the file, then run it again.
- **The desktop app never appears.** Check `~/bin/desktop.log`.
