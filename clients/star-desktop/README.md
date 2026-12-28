# Star Desktop

Star Desktop is our app: a desktop app, a mobile app, and a web UI that the
daemon serves. It is the pinned upstream app plus the patches in `patches/`,
not a second product. Star drives all of them as one **ACP provider**, the
same way the app drives Claude Code, Codex or Copilot.

The app runs any [Agent Client Protocol](https://agentclientprotocol.com/)
agent, and `star acp` speaks ACP over stdio. The installed app is called **Star
Desktop** everywhere a user can see it: the Start Menu entry, the window title,
the apps list, the uninstall entry, the publisher and the shortcut icon.

## What is wired

One entry in the app's config (`$PASEO_HOME/config.json`, default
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
names the launcher by its absolute path, so the app can spawn Star even when
the environment it starts from does not carry the install directory on PATH
(the Finder and the Start Menu do not read a shell profile). The launcher
also passes its own path along, so this works for a launcher installed
anywhere, not just in `~/bin`; a core run with no launcher information (a
checkout, `go run`) falls back to `star`, but it never replaces an entry
that already names a real file.

`star desktop` still writes the entry for an app home the launcher does not
manage, merging into whatever is already there: other providers, the daemon
settings and the `features.webUi` flag all survive. `star desktop --check`
exits non-zero unless it is wired, and `star desktop --print` shows the entry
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

1. wires Star into the app's config (it runs before every network step,
   and hands the core the launcher's absolute path),
2. removes the app the old install left behind — its uninstaller runs, and its
   Start Menu entries go, before any network work, so a feed with no desktop
   installer cannot leave an old shortcut in place,
3. silently installs the latest Star Desktop per-user (no admin) and opens it
   on a first install,
4. writes one Start Menu entry on Windows,
   `Programs\Star Desktop.lnk` — the same file the installer writes, so the
   menu holds one entry and not two.

Every later `star` launch repeats the wiring, so a config the app rewrote, or
an install that moved, is repaired without the user doing anything. The same
launch also replaces an older app with the latest Star Desktop, in step with
the core update, and prints one line saying what it did or why it could not.
`star --auto-update off` stops both updates and stays off across restarts.

If the background install fails, finish it by hand in one step:

```sh
star desktop --install
```

It installs or updates Star Desktop from the latest release, ignores
`--auto-update off`, and prints one line with the result. Set
`STAR_DESKTOP_INSTALLER` to an installer file to install that file instead.

Everything happens in the background on `~/bin/desktop.log`, so the terminal
stays with the Star TUI.

## Requirements

- A **Star install on disk**. The provider entry names the launcher by its
  absolute path, so it does not have to be on PATH; the app spawns that path
  directly. Install the launcher wherever you like and run it once.
- The Star Desktop installer. Releases up to `v0.1.253` do not publish one;
  the release workflow now builds installers for Windows, macOS and Linux,
  and they first appear in the next release. If auto-install fails, run
  `star desktop --install`. A clean install on Windows is described in
  [docs/star-desktop-clean-install.md](../../docs/star-desktop-clean-install.md).

## Run the web UI by hand

```sh
stard daemon config set features.webUi.enabled true
stard daemon start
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

Star Desktop is built from the pinned upstream tree plus `patches/`. The
release workflow builds it on Windows, macOS and Linux and publishes
`Star-Desktop-Setup-<version>-x64.exe`, `Star-Desktop-<version>-x64.dmg`,
`Star-Desktop-<version>-arm64.dmg`, and `Star-Desktop-x86_64.AppImage` (plus
`.deb`, `.rpm`, `.tar.gz` and the update manifests `latest*.yml`). Releases up
to `v0.1.253` predate this job; those assets first appear in the next release.
If `star` cannot fetch the app on its own, run `star desktop --install`. See
[docs/star-desktop-clean-install.md](../../docs/star-desktop-clean-install.md).

## Troubleshooting

- **No Star in the provider list.** The app was already open before Star
  wired itself in: reopen the app. To wire it without reopening, run
  `star desktop`.
- **"Failed to spawn agent".** The launcher moved after the entry was
  written: run `star` once to rewrite its path, then reopen the app.
- **`star desktop` says the config is not valid JSON.** The app's config is
  shared state, so the command refuses to rewrite a file it cannot read.
  Fix or move the file, then run it again.
- **The desktop app never appears.** Check `~/bin/desktop.log`. Run
  `star desktop --install` to finish the install by hand in one step. If the
  latest release has no Star Desktop installer, that release predates the
  desktop build job and the command says so; the next release includes the
  installers.
