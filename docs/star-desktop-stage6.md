# Star Desktop — stage 6: the decisions, applied

Issue: [#51](https://github.com/GenLabsAI/star/issues/51). This stage applies
the seven decisions ccocks made on 9 December 2026 to the pinned tree and the
patch set. Nothing is pushed to `main`, merged, released or signed.

Upstream stays Paseo **v0.20.2** (`6d9c2f71`). The desktop code is the 18
patches in `patches/`, applied in order to a clean checkout of that commit.

## Decisions

| Decision | Applied |
| -------- | ------- |
| 1. Licence | We keep `LICENSE.paseo` and the upstream copyright. `NOTICE` names the change. `patches/*.patch` lists every changed file. The name and the logo are gone from the app's own UI strings; the state paths and the disabled relay endpoint that keep the name are listed under "Kept on purpose". |
| 2. One repo | The patches, the docs, the launcher and the release feed are all `GenLabsAI/star`. No second repo. |
| 3. Links and addresses | The Help/About Docs link still opens `paseo.sh/docs`. The `deb`/`rpm` maintainer is `GenLabs <help@genlabs.dev>`. `homepage` is `https://deca.genlabs.dev`. |
| 4. The mark | The placeholder star art stays. Every icon is still generated from `assets/brand/marks/star-white.svg` and `star-black.svg`; replacing the art and rebuilding is the whole swap. |
| 5. Internals | `star://` replaces `paseo://` (patch 0010). The CLI is `stard` and the desktop starts it as its background service (patch 0011). `PASEO_HOME`, `~/.paseo`, port 6767 and `paseo.json` are left alone (see below). |
| 6. The relay | Off. A fresh config gets `daemon.relay.enabled: false`, the server default is off, and the pairing flows are behind a flag that is off (patch 0012). |
| 7. Signing | None. The patches leave signing as upstream has it; the launcher installs the app, so nobody runs a browser installer. |

## `star://`

Patch `0010-star-url-scheme.patch`.

- `packages/protocol/src/internal-link.ts` exports `STAR_LINK_SCHEME = "star:"`.
  Every link to an agent, a workspace or a settings page is built as
  `star://h/...`, `star://h/.../workspace/...` or `star://settings/...`.
- The desktop's own page address is `star://app/...`
  (`APP_SCHEME` in `packages/desktop/src/main.ts`).
- `electron-builder.yml` registers only the `star` protocol. `app.config.js`
  (the unshipped mobile target) uses the same scheme.
- The tests that used `paseo://` now use `star://`.

`paseo://` links from an old install no longer route. That is deliberate: a
white-labelled app must not answer to the old scheme. The app never puts the
old scheme in a link it generates.

## `stard`

Patch `0011-stard-cli-and-service.patch`.

- The CLI binary is `stard` (`stard.cmd` on Windows). Its package entry is
  `@getpaseo/cli/bin/stard`; the package name stays, because it is an internal
  npm name and not on screen.
- `stard --help` calls itself `stard`. The daemon commands are
  `stard daemon start`, `stard daemon status` and `stard daemon run`.
- The desktop starts its background service with `stard daemon run --home
  <home>` and supervises that process. The daemon under it is the same
  supervisor as before.
- The bundled shell wrapper, the Windows wrapper, the CLI install shim
  (`~/.local/bin/stard`) and the packaged smoke test point at `stard` and at
  the renamed `Star Desktop` executable and helper.
- The in-app text that names the CLI (run `stard daemon status`, a kept
  foreign command) says `stard` in every locale.

Why not `star`: the TUI binary owns that name. `star` stays the launcher/TUI;
`stard` is the desktop service CLI.

## The relay is off

Patch `0012-relay-off-by-default.patch`.

- `resolveConfigFromPersisted` uses `false` when the config has no relay
  choice. A persisted value still wins, and a `PASEO_RELAY_ENABLED` or CLI
  override still wins.
- `generateLocalPairingOffer` defaults to off.
- `star desktop` (and the launcher on every start) writes
  `daemon.relay.enabled: false` into a config that has no choice yet. It never
  overwrites an explicit `true`.
- A new `SHOW_FEATURES.relayPairing` flag is `false`. It hides the relay row,
  the pair-device action and tile, the QR scan and the pair-link paste. The
  code stays and comes back by setting the flag to `true`.
- With the relay off, the Phone step of setup never appears (setup itself is
  skipped).

Nothing starts the relay by itself. The owner's phone talks to the cloud, not
to the relay.

## Feed and package metadata

Patch `0013-our-feed-and-package-metadata.patch`.

- `publish.owner/repo` is `GenLabsAI/star`.
- The download link in the update dialog points at
  `https://github.com/GenLabsAI/star/releases/download` and the
  `Star-Desktop-<version>-arm64.dmg` asset.
- The Linux package metadata uses `maintainer: "GenLabs <help@genlabs.dev>"`.
- `packages/desktop/package.json` uses `homepage: "https://deca.genlabs.dev"`.

The launcher (`launcher/src/desktop.rs`) now reads this repository's release
feed, looks for the `Star-Desktop-*` assets, installs into `Star Desktop`
folders, and owns the `Star Desktop` Start Menu entry and the
`star-desktop.AppImage` / `star-desktop.desktop` pair on Linux.

## One app after the switch

The launcher's marker file is now `star-desktop-version`. The old marker was
`desktop-version`, so an old install never looks current.

On the first run after the switch:

1. If we can prove we installed the old app (the old marker exists), the old
   uninstaller runs silently. On Windows a failure stops the setup and writes
   the reason to `~/bin/desktop.log`, so two daemons never fight for the port.
2. The Star Desktop installer runs.
3. Leftover old shortcuts and menu entries are removed. The new one is kept.

An install the launcher cannot prove it made (for example, somebody downloaded
the old app by hand) is left alone and logged. We never delete an app we did not
install.

## Kept on purpose

These still carry the Paseo name. Each is user state or an upstream format, so
renaming it would move data or break a working install:

- `$PASEO_HOME`, `~/.paseo`, `PASEO_*` environment variables, port 6767.
- `paseo.json`, Paseo's per-project agent config file.
- `appId: sh.paseo.desktop`. It is the upgrade identity: keeping it lets our
  installer replace the old app in place, with one app and one shortcut. It is
  not shown to the user.
- The internal npm package names `@getpaseo/*` and the IPC channel prefixes
  `paseo:`. They are not on screen.
- The updater directory `sh.paseo.desktop.ShipIt`.
- Paseo's own relay endpoint strings. The relay is off, so they are not used
  unless a user turns it on.
- Attribution: `LICENSE.paseo`, `NOTICE`, and the pinned commit in the patch
  README.

## Small fixes found while running it

- `0014-docs-links-stay-upstream.patch` puts the Help/About and settings docs
  links back on `https://paseo.sh/docs...`, as decided.
- `0015-web-manifest-branding.patch` changes the web app manifest and the iOS
  web-app title from Paseo to Star Desktop.
- `0016-cli-help-branding.patch` removes Paseo from `stard --help`, hides the
  `onboard`, `pair` and `hub` commands from help (the code stays), and renames
  the CLI's own description.
- `0017-empty-state-wording.patch` changes the empty workspace cards to
  "Setup Star" and "Open a Star session", with no other provider names.
- `0018-scheme-classification.patch` moves the last `PASEO_LINK_SCHEME` use in
  `link-classification.ts` to `STAR_LINK_SCHEME`.

## Build and check

```sh
git clone https://github.com/getpaseo/paseo.git paseo
cd paseo && git checkout 6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6
for p in ../star/patches/00*.patch; do git apply "$p"; done
npm ci
npm run build:server
npm run build:daemon-web-ui
cd packages/desktop && npm run build
```

All 18 patches apply in order to a clean `6d9c2f71` checkout. On this machine
the daemon built, the web UI exported, and `stard daemon start` served the app;
the frames on `proof/issue-51-desktop-branding` come from that run.

The Electron build needs the full `npm ci`, electron-builder and the platform
toolchain. This box has no display server and no glib/GTK libraries and does not
allow root, so the Electron app and its installer were **not** built or run. The
frames show the app's renderer in a headless browser connected to the patched
daemon, not an Electron window.
