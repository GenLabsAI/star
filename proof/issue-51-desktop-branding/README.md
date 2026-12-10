# Proof — Star Desktop white-label (issue #51)

These are colour frames from the patched Paseo v0.20.2 tree (`6d9c2f71`) running
on this machine on 10 December 2026. Every frame is 1700×1000.

The daemon was built from the patched tree, started with
`stard daemon start --home .build/proof-home`, and served the rebuilt web UI.
The browser connected to that daemon and the shots were taken from the running
app. Frames 04–06 are the captured stdout of the listed commands, rendered at
1700×1000; they are not screenshots of a terminal emulator.

![Star Desktop opens](frames/01-star-desktop-open.png)

**01 — Star Desktop opens.** The app starts on the patched daemon: the star
mark, the `star` project registered in the proof home and this workspace in the
sidebar, the Star brand footer, and empty-state cards that name only Star. No
Paseo name or logo.

![Settings About](frames/02-about.png)

**02 — Settings → About.** The About page from the running app shows the
version and the Star footer. The docs links stay on `paseo.sh/docs` by decision.

![Daemon settings](frames/03-daemon.png)

**03 — Settings → Daemon.** The daemon is online and the page has no relay
section: the relay row, pairing tile and QR flows are behind the off
`relayPairing` flag.

![stard help](frames/04-stard-help.png)

**04 — `stard --help`.** The CLI is `stard`, not `star` (the TUI owns that
name). The help heading says Star Desktop CLI, and onboarding, pairing and hub
commands are hidden from help. The `~/.paseo` default is kept on purpose as
state (decision 5c).

![star links](frames/05-star-links.png)

**05 — `star://` links.** Built with the patched protocol: agent, workspace and
settings links come out as `star://…`, and each parses back to its target. The
same link with the old `paseo://` scheme does not parse, so the old scheme no
longer routes.

![relay off](frames/06-relay-off.png)

**06 — Relay off.** `stard daemon status` reports the daemon running, and
`daemon.relay.enabled` in the proof home's `config.json` is `false`.

## What was run

- All 18 patches in `patches/` applied in order to a clean `6d9c2f71` checkout.
- `npm ci`, `npm run build:server`, `npm run build:daemon-web-ui`, and the CLI
  workspace build.
- `stard daemon start`, `stard daemon status`, `stard --help`.
- Go tests for `internal/cmd` (including `star desktop` writing
  `daemon.relay.enabled: false` only when absent) and `cargo test --lib` for the
  launcher: passed.

## What was not run

- **Electron was not built and no Electron window was captured.** This box has
  no display server, no glib/GTK libraries, and no root to install them. The
  frames show the app's renderer in a headless browser connected to the patched
  daemon.
- The desktop installer, the deb/rpm packages and signing were not produced.
- No provider agent was started; the frames show the app shell, settings and
  daemon, not a conversation.

## Kept on purpose

`PASEO_HOME`, `~/.paseo`, `PASEO_*`, port 6767 and `paseo.json` keep their names
because they hold user state or an upstream format. `appId: sh.paseo.desktop`
is the upgrade identity and is not shown. The disabled relay config still holds
Paseo's relay endpoint string, but nothing enables or uses it.
