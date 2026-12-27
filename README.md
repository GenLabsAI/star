# Star

Star is a terminal AI coding assistant — a rebranded fork of Crush (by Charm), built as a two-binary product:

- **star.exe** (Rust launcher, ~200KB) — the fast-start splash + splash banner + self-update.
- **star-core.exe** (Go core) — the agent, TUI, LSP, MCP, hooks, and all the real work.

The launcher prints a gold breathing-star splash on the alt screen, hands the terminal to the Go core once it's ready, and keeps itself in sync with every other running instance during in-place updates.

## Quick start

1. Get `star` / `star.exe` and `star-core` / `star-core.exe` for your platform (see Releases below).
2. Put them in `~/bin` (`%USERPROFILE%\bin` on Windows). The launcher runs the core from there and keeps downloaded versions in `~/bin/versions`.
3. Run `star` / `star.exe`. It shows the splash, then starts the core and hands over the terminal.

## Updating

Every `star` launch checks for a newer release and, when there is one, installs `star-core` before starting it. The install goes into a versioned directory under `bin/` and only then moves the `current` pointer, so a session that is already running keeps the binary it started from and the next launch uses the new one. The same startup pass also brings Star Desktop to its latest release, so the terminal agent and the desktop app do not drift apart. Each result is one line on the terminal: what was installed, or what failed and why.

If Star Desktop does not install or update on its own, finish it by hand in one step:

```sh
star desktop --install
```

It installs or updates Star Desktop from the latest release and prints one line with the result. `STAR_DESKTOP_INSTALLER=/path/to/installer star desktop --install` installs a local installer file instead.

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

The installed app is called Star Desktop everywhere a user can see it: the
Start Menu entry, the window title, the apps list, the uninstall entry, the
publisher and the shortcut icon. Releases up to `v0.1.254` publish `star` and
`star-core` only, so no Star Desktop installer could be downloaded yet. The
release workflow now builds Star Desktop installers for Windows
(`Star-Desktop-Setup-<version>-x64.exe`), macOS (`Star-Desktop-<version>-x64.dmg`
and `-arm64.dmg`), and Linux (`Star-Desktop-x86_64.AppImage`), plus the update
manifests the app reads. Those assets first appear in the release after this
workflow change. If auto-install still fails, run `star desktop --install`; see
[docs/star-desktop-clean-install.md](docs/star-desktop-clean-install.md) for the
Windows steps.

See [clients/star-desktop](clients/star-desktop/README.md) for the entry and
what both clients read, and [demo/star-desktop](demo/star-desktop/README.md)
for the web UI on its own. The branding work is described in
[docs/star-desktop-rebrand.md](docs/star-desktop-rebrand.md) and
[docs/star-desktop-stage6.md](docs/star-desktop-stage6.md).

## Releases

Releases are triggered by pushes to `main` (and `workflow_dispatch`). Each release publishes `star` / `star.exe` (launcher) and `star-core` / `star-core.exe` (Go core) for Windows, Linux (amd64/arm64), and macOS (amd64/arm64), plus checksums. The workflow also builds Star Desktop installers and their update manifests (`latest*.yml`) for Windows, macOS and Linux.

Each release has a companion news entry in the [Chronicle](news/). If you want the short version of what changed and why, start there.

## Development

- Go core: `go build -o star-core.exe ./main.go` (or `go build .` on the host platform).
- Rust launcher: `cd launcher && cargo build --release` (produces `launcher/target/release/star.exe` on Windows, `star` elsewhere).

## License

MIT
