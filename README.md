# Star

Star is a terminal AI coding assistant — a rebranded fork of Crush (by Charm), built as a two-binary product:

- **star.exe** (Rust launcher, ~200KB) — the fast-start splash + splash banner + self-update.
- **star-core.exe** (Go core) — the agent, TUI, LSP, MCP, hooks, and all the real work.

The launcher prints a gold breathing-star splash on the alt screen, hands the terminal to the Go core once it's ready, and keeps itself in sync with every other running instance during in-place updates.

## Quick start

On Linux and macOS, install Star with one command:

```sh
curl -fsSL https://github.com/GenLabsAI/star/releases/latest/download/star-install.sh | bash
```

The script downloads the launcher and core for your OS and CPU from the latest release, checks them against the release's `checksums.txt`, puts `star` and `star-core` in `~/bin`, and adds `~/bin` to `PATH` in your shell profile. Run it again to update.

On Windows, download `star-windows-amd64.exe` from the latest release, save it as `star.exe` in `%USERPROFILE%\bin`, add that folder to `PATH`, and run `star`.

Run `star`. On first launch it downloads Star Desktop for your platform, then starts the TUI. The launcher keeps the core in `~/bin/versions/<version>/star-core` and Star Desktop in its per-user app folder, and records the version of each.

## Updating

Every `star` launch asks the latest release for the core and Star Desktop versions, then downloads whatever is missing or older: the core first, then Star Desktop. Each download is checked against the release's `checksums.txt` before it is used, and lands in a temporary file that is swapped in, so a broken download never leaves half an app behind.

The core install goes into a versioned directory under `bin/` and only then moves the `current` pointer, so a session that is already running keeps the binary it started from and the next launch uses the new one. Star Desktop is installed silently per user, with one Start Menu entry called Star Desktop.

Nothing blocks the terminal. A failed desktop download still starts the TUI, and the launcher prints one plain line about what could not be updated when the TUI exits. The core does not run its own update check when the launcher started it: the launcher is the one updater, and it verifies what it installs.

The launcher does not replace itself. When a release includes launcher changes (the splash handoff is one), download `star` / `star.exe` from the release archive and replace the current launcher with it.

### Turning auto-update off

```sh
star --auto-update off     # or: star --auto-update=off
star --auto-update status
star --auto-update on
```

The setting is an `auto-update` file beside the downloaded versions in `bin/`, so it survives a restart. Setting `STAR_NO_AUTO_UPDATE=1` in the environment turns it off too. Either way it only stops a working install from being replaced: a machine with no core, or no desktop app, still gets its first install.

## Configuration

Star reads `crushrc` (a bash-powered config using builtins like `provider`, `model`, `mcp`, `lsp`, `permissions`, `hook`, `options`) and `crush.json`. Config and context files (`AGENTS.md`, `CRUSH.md`, `CLAUDE.md`, `GEMINI.md` and `.local` variants) are discovered from the working directory.

## Desktop and web UI

Star Desktop is our app. It is built from a pinned upstream commit plus the
patch set in `patches/`, so the desktop code, the docs and the releases all live
in this repository. The launcher installs Star Desktop in the background and
wires Star into it on every launch, before it touches the network, so both the
desktop app and the web UI the daemon serves list Star with no setup step and
without Star having to be on the app's PATH. `star desktop` only repairs a
config by hand; `star desktop --check` says whether it is wired.

The desktop app starts its background service with `stard`. Deep links use the
`star://` scheme. The relay ships off: a fresh config gets
`daemon.relay.enabled: false`, and no pairing flow is offered.

See [clients/star-desktop](clients/star-desktop/README.md) for the entry and
what both clients read, and [demo/star-desktop](demo/star-desktop/README.md)
for the web UI on its own. The branding work is described in
[docs/star-desktop-rebrand.md](docs/star-desktop-rebrand.md) and
[docs/star-desktop-stage6.md](docs/star-desktop-stage6.md).

## Releases

Releases are triggered by pushes to `main` (and `workflow_dispatch`). Each release publishes `star` / `star.exe` (launcher) and `star-core` / `star-core.exe` (Go core) for Windows, Linux (amd64/arm64), and macOS (amd64/arm64), plus checksums.

Each release has a companion news entry in the [Chronicle](news/). If you want the short version of what changed and why, start there.

## Development

- Go core: `go build -o star-core.exe ./main.go` (or `go build .` on the host platform).
- Rust launcher: `cd launcher && cargo build --release` (produces `launcher/target/release/star.exe` on Windows, `star` elsewhere).

## License

MIT
