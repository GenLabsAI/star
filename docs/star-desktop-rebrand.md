# Star Desktop rebrand — stage 1: inventory and patch set

> Stage 2 (`docs/star-desktop-stage2.md`) adds no-wizard first open, seeded
> projects, the two-entry host picker with Cloud, Star first in every list, and
> the fix for the blocked `initialize` handshake.

> Stage 6 (`docs/star-desktop-stage6.md`) applies the owner's seven decisions:
> `star://`, the `stard` CLI, the relay off, our feed and package metadata. Where
> this stage-1 document says a name must stay, stage 6 is the current answer.

Issue: [#51 "Star Desktop is our app, not Paseo"](https://github.com/GenLabsAI/star/issues/51).
Plan: the issue's first comment (id 7532196604, approved by ccocks).

This document is stage 1 only: the pinned upstream version, the full inventory of
user-visible "Paseo", and the patch set that renames what is safe. It does not
release, sign, install or change the launcher.

The approved approach stays: **build from a pinned upstream commit plus our
patch set**. We do not fork.

---

## 1. Pinned upstream version

The launcher installs "the latest Paseo release" today: `launcher/src/desktop.rs`
reads `https://api.github.com/repos/getpaseo/paseo/releases/latest` and picks an
asset by name suffix and CPU architecture. On 2026-12-08 that endpoint returned:

| Item | Value |
| ---- | ----- |
| Version | **v0.20.2** |
| Commit (source tree of the tag) | **`6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`** |
| Annotated tag object | `4174308e4464f35e2dfe37afcd9841f0c38a6f98` |
| Release URL | <https://github.com/getpaseo/paseo/releases/tag/v0.20.2> |
| Published | 2026-12-08T03:35:40Z |

The plan was written when v0.20.1 was latest. Upstream shipped v0.20.2 before this
stage ran, so every item below is read from v0.20.2.

Commands used to pin it:

```sh
curl -sSL https://api.github.com/repos/getpaseo/paseo/releases/latest
curl -sSL https://api.github.com/repos/getpaseo/paseo/releases/tags/v0.20.2
curl -sSL https://api.github.com/repos/getpaseo/paseo/git/ref/tags/v0.20.2
git clone --depth 1 --branch v0.20.2 https://github.com/getpaseo/paseo.git /tmp/upstream-paseo
git -C /tmp/upstream-paseo rev-parse HEAD   # 6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6
```

Assets in that release that the launcher can pick (names are user-visible in the
download and in the install folder):

```
Paseo-Setup-0.20.2-x64.exe      Paseo-Setup-0.20.2-arm64.exe
Paseo-0.20.2-x64.dmg            Paseo-0.20.2-arm64.dmg
Paseo-x86_64.AppImage           Paseo-0.20.2-amd64.deb
Paseo-0.20.2-x86_64.rpm         paseo-v0.20.2-android.apk
latest.yml  latest-mac.yml  latest-linux.yml  (+ .blockmap files)
```

## 2. Inventory: every user-visible "Paseo"

Where it lives is a path in `getpaseo/paseo` at `6d9c2f71` unless it says Star.
**must-stay** = renaming it breaks upgrades, data paths, the protocol or the
relay. **safe** = our words or our artwork, so we rename it.

### 2.1 Product name and installer

| # | Where | What the user sees | Verdict | Patch |
| - | ----- | ------------------ | ------- | ----- |
| 1 | `packages/desktop/electron-builder.yml:3` `productName: Paseo` | Installer name, Apps & Features, Dock, `%LOCALAPPDATA%\Programs\Paseo`, app-data folder | safe | 0001 |
| 2 | `electron-builder.yml:4` `executableName: Paseo` | `Paseo.exe`, `Paseo.app`, process name | safe | 0001 |
| 3 | `packages/desktop/scripts/after-pack.js:8`, `after-sign.js:5` `EXECUTABLE_NAME` | Selects the bundle to sign and patch; a mismatch breaks packaging | safe (must move with #2) | 0001 |
| 4 | `electron-builder.yml:43,67,95,97` artifact names `Paseo-*` | Download filenames; the Star launcher matches them | safe | 0001 |
| 5 | `electron-builder.yml:69` `vendor: "Paseo"` | `deb`/`rpm` package metadata | safe | 0001 |
| 6 | `electron-builder.yml:89` `--class=Paseo` | Linux window class, shown by taskbars | safe | 0001 |
| 7 | `electron-builder.yml:5-8` `protocols: name: Paseo agent link` | Protocol-handler label | safe | 0001 |
| 8 | `electron-builder.yml:7` `schemes: [paseo]` + `main.ts:135` `APP_SCHEME` | `paseo://` links (pairing, deep links) | **must-stay** in stage 1 | no |
| 9 | `electron-builder.yml:2` `appId: sh.paseo.desktop` | Identity for upgrades, single-instance data and app-data folder | **must-stay** in stage 1 | no |
| 10 | `packages/desktop/package.json` `description`, `desktopName: Paseo.desktop` | Linux `.desktop` file name, package metadata | safe | 0001 |
| 11 | `packages/desktop/package.json` `homepage: https://paseo.sh` | Metadata link, shown by some app stores | **blocked**: needs our site URL | no |
| 12 | `electron-builder.yml:68` `maintainer: Mohamed Boudra <hello@moboudra.com>` | `deb`/`rpm` maintainer field | **blocked**: needs our support address | no |
| 13 | `packages/desktop/bin/paseo`, `bin/paseo.cmd` | The bundled `paseo` CLI | **must-stay** in stage 1 (CLI keeps its name) | no |

### 2.2 Window, menus, About, splash

| # | Where | What the user sees | Verdict | Patch |
| - | ----- | ------------------ | ------- | ----- |
| 14 | `packages/desktop/src/main.ts:138` `APP_NAME` default | App name, Dock name, notification source | safe | 0001 |
| 15 | `main.ts:158` `app.setName(APP_NAME)` | Same, at startup | safe (follows #14) | 0001 |
| 16 | `main.ts:883` window `title` | Window title, task switcher | safe (follows #14) | 0001 |
| 17 | `packages/desktop/src/features/menu.ts:80` `label: app.name` + `{ role: "about" }` | macOS app menu and About item | safe (follows #14; no literal) | — |
| 18 | About panel in-app: `packages/app/src/i18n/resources/en.ts:1431` (`desktop.appName: "Paseo"`) and the `desktop.about.*` block | Settings → About: product name, version, channel, update text | safe | 0003 |
| 19 | `packages/desktop/src/window/window-manager.ts:331` `"Open Link in Paseo"` | Right-click menu item | safe | 0001 |
| 20 | `packages/app/src/screens/startup-splash-screen.tsx:36-37` `DOCS_URL`, `GITHUB_ISSUE_URL` | Splash: docs button, "report a problem" button | safe | 0003 |
| 21 | `packages/app/src/components/icons/paseo-logo.tsx` (butterfly path) | Logo on splash, welcome, onboarding, open-project | safe (art only; component name stays) | 0002 |
| 22 | `packages/app/src/native-splash/internal/launch-surface.android.tsx` | Android launch splash | safe, but mobile is out of v1 scope | 0002 (shared art) |
| 23 | Tray menu | None upstream | nothing to change | — |

### 2.3 Icons

| # | Where | What the user sees | Verdict | Patch |
| - | ----- | ------------------ | ------- | ----- |
| 24 | `packages/desktop/assets/icon.icon/` (Icon Composer document: `icon.json` + `Assets/butterfly.svg`) | macOS app icon (Liquid Glass), used by Xcode `actool` | safe | 0002 |
| 25 | `packages/desktop/assets/icon.icns`, `icon.ico`, `icon.png`, `32x32.png`, `64x64.png`, `128x128.png`, `128x128@2x.png`, `icon-dev.png` | Windows, macOS (dev), Linux icons | safe, but **binary**: regenerate, see §4 | 0002 changes the generator, not the binaries |
| 26 | `assets/brand/marks/paseo-*.svg`, `assets/brand/app-icons/*` | Source art for all icons | safe | 0002 |
| 27 | `assets/brand/build-app-icons.mjs` | Generator: reads `marks/paseo-white.svg`, names the Icon Composer layer `butterfly.svg` | safe | 0002 |
| 28 | `packages/app/assets/images/` (`Paseo.icon`, `butterfly-*.svg`, `favicon*.svg/png`, `icon.png`, `splash-icon.png`, `notification-icon.png`) | Web favicons and mobile app icons | safe, regenerated by the same generator; mobile out of v1 scope | 0002 (generator) |

### 2.4 Web UI and mobile strings

| # | Where | What the user sees | Verdict | Patch |
| - | ----- | ------------------ | ------- | ----- |
| 29 | `packages/app/src/i18n/resources/*.ts` (10 locales + `plugin-gallery.ts`, `plugin-settings.ts`, `resources.test.ts`) | Every product-name string in the shared bundle: onboarding, quit dialog, update dialogs, diagnostics, relay hints, plugin warnings, About. 504 occurrences | safe, **except** the lines excluded below | 0003 |
| 30 | `packages/app/public/index.html:17` `<title>%WEB_TITLE%</title>` | Web UI tab title (value injected at build; no literal `Paseo` in the file) | safe, no change needed | — |
| 31 | `packages/app/src/desktop/updates/desktop-updates.ts:52` `RELEASE_DOWNLOAD_BASE_URL`, `:244` dmg filename | "Download for Apple Silicon" link in the update dialog | **blocked**: this is the update feed | no |
| 32 | Mobile app (`packages/app` Expo project, `app.config.js`, package `sh.paseo`, scheme `paseo://`) | Name, icon and scheme on the phone | out of v1 scope | no |
| 33 | Unicode strings that name the **`paseo` CLI** (`en.ts:1799,1800,1802,3422`), the **relay** (`en.ts:2390,2398`), and **upstream skills** (`en.ts:3535`) | CLI install/uninstall text, relay help, skills cleanup text | **must-stay** in stage 1 (they describe the un-renamed CLI and Paseo's relay) | excluded |

### 2.5 Updater, phone-home, protocol, data paths

| # | Where | What the user sees | Verdict | Patch |
| - | ----- | ------------------ | ------- | ----- |
| 34 | `electron-builder.yml:39-41` `publish: provider: github, owner: getpaseo, repo: paseo` | Auto-update feed (`latest*.yml`, blockmaps, installers) | **must-stay** until ccocks picks our feed | no |
| 35 | Generated `latest.yml`, `latest-mac.yml`, `latest-linux.yml` | Updater metadata | follows #34 | no |
| 36 | Telemetry / account | None found. No analytics, no account, no phone-home | keep "no telemetry" | — |
| 37 | Relay defaults: `packages/server/src/server/config.ts:41-42` (`relay.paseo.sh:443`, `https://app.paseo.sh`), `pairing-offer.ts:36-40`, `bootstrap.ts` | Pairing QR, remote-connect text | **must-stay**: relay traffic goes to Paseo's server; ccocks decides | no |
| 38 | `packages/server/src/server/paseo-home.ts:15` `PASEO_HOME`, default `~/.paseo` | Config, daemon logs, credentials | **must-stay** in stage 1 | no |
| 39 | `paseo` daemon and CLI, port `6767`, `$PASEO_PORT` | Logs, docs, commands | **must-stay** in stage 1 | no |
| 40 | `PASEO_TEST_APP_NAME`, `PASEO_DEBUG`, `PASEO_DISABLE_SINGLE_INSTANCE_LOCK`, `PASEO_*_BUILD` | Test and build switches | **must-stay** (internal, used by upstream tests) | no |

### 2.6 Our launcher, logs and error text (Star repo)

Nothing here is changed in this stage: the launcher must keep installing the
current app until our build and feed exist.

| # | Where | What the user sees | Verdict | Stage |
| - | ----- | ------------------ | ------- | ----- |
| 41 | `launcher/src/desktop.rs:46` `DESKTOP_RELEASE_LATEST` | Which app we download | safe, but needs the feed | 2 |
| 42 | `launcher/src/desktop.rs:47` `APP_NAME = "Paseo"` | Folder probe, Start Menu folder, shortcut name | safe, with migration | 2 |
| 43 | `desktop.rs:88,94` log lines `setting up Star Desktop (Paseo) <tag>`, `Star Desktop (Paseo) <tag> is ready` | `~/bin/desktop.log` | safe | 2 |
| 44 | `desktop.rs` error text `Star is not wired into Paseo…`, `could not wire Star into Paseo…`, `desktop installer finished but no Paseo app was found in …` | `~/bin/desktop.log` | safe | 2 |
| 45 | `desktop.rs` Linux names `paseo.AppImage`, `paseo.desktop`, `Name=Paseo` | App menu entry, file name | safe, with migration | 2 |
| 46 | `desktop.rs` probes `%LOCALAPPDATA%\Programs\Paseo`, `*Paseo*.app`, `Paseo.lnk` | Finds the installed app | safe, keep the old paths for migration | 2 |
| 47 | `launcher/src/main.rs:179` comment "Paseo needs an absolute path" | Source comment only | safe | 2 |
| 48 | `launcher/tests/desktop_e2e.rs:52,53` test paths | Test only | follows #45 | 2 |
| 49 | `star-install.ps1:324` "the Paseo desktop app installs itself" | Install script output | safe | 2 |
| 50 | `README.md`, `AGENTS.md`, `clients/paseo-star/README.md`, `demo/paseo-star/*` | Docs prose | safe | 2 |
| 51 | `internal/cmd/paseo.go` `star paseo` command name, `$PASEO_HOME` help text | Terminal help and output | command name **must-stay** (scripts, launcher call); prose safe | 2 |
| 52 | Provider key `star`, `extends: "acp"`, config keys | Paseo config format | **must-stay** | — |

## 3. Licence flag (not resolved)

The plan said the root `LICENSE` is Apache-2.0 and a rendered README snapshot
says AGPL-3.0. At `6d9c2f71` there is **no AGPL text anywhere** in the tree; the
only mention is a changelog line that a Nix package wrongly *reported* AGPL
instead of Apache-2.0 (`CHANGELOG.zh-CN.md:1247`, upstream PR #7415):

- `LICENSE` — "Copyright (c) 2025-present Mohamed Boudra … Paseo is licensed
  under the Apache License, Version 2.0", with a third-party-components carve-out.
- `package.json:14` and every `packages/*/package.json` — `"license": "Apache-2.0"`.
- `README.md:236` — `Apache-2.0`.

That likely explains the contradiction, but it does **not** settle it. Apache-2.0
also requires us to keep copyright and NOTICE text and to mark modified files.
This is ccocks's call; nothing here depends on it.

## 4. The patch set

Apply to a clean checkout of `6d9c2f71`. Each file is a `git diff` of one group.

```sh
git clone https://github.com/getpaseo/paseo.git paseo
cd paseo && git checkout 6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6
for p in ../star/patches/00*.patch; do git apply "$p"; done
```

| Patch | Files | Effect |
| ----- | ----- | ------ |
| `0001-desktop-package-branding.patch` | `electron-builder.yml`, `desktop/package.json`, `after-pack.js`, `after-sign.js`, `main.ts`, `window-manager.ts` | Product name, executable name, artifact names, Linux vendor and window class, protocol label, app name, window title, context-menu item. Keeps `appId`, `paseo://`, the feed and the bundled `paseo` CLI. |
| `0002-brand-mark-and-app-icons.patch` | `assets/brand/marks/star-{white,black}.svg` (new), `assets/brand/build-app-icons.mjs`, `packages/desktop/assets/icon.icon/`, `paseo-logo.tsx` | A stroked star mark, the generator pointed at it, the Icon Composer layer renamed from `butterfly.svg` to `star.svg`, and the in-app logo replaced. |
| `0003-app-ui-strings-and-links.patch` | 13 i18n files, splash screen, sidebar help, community links, diagnostics | 504 product-name strings across 10 locales, plus the splash docs and issue links and the community link, now pointing at `GenLabsAI/star`. |

Verified: all three apply with `git apply --check` and then in order to a fresh
checkout of the tag (26 files changed, 535 insertions, 532 deletions).

What the patches deliberately do **not** change: `appId`, `paseo://`, the
`publish` feed, `maintainer`, `homepage`, `RELEASE_DOWNLOAD_BASE_URL`, the
`paseo` CLI strings, relay strings and defaults, `PASEO_HOME`/`~/.paseo`,
port 6767, and the plugin-gallery links (we have no plugin repo).

### Icons are generated, so the binaries are not in the patch

`assets/brand/build-app-icons.mjs` writes every icon: `icon.icns`, `icon.ico`,
`icon.png`, the sized PNGs, `icon-dev.png`, the Icon Composer document, and the
web/mobile icons. The checked-in binaries at the tag are Paseo butterflies. Patch
0002 points the generator at the star mark and adds the icon step to the desktop
build script (`node ../../assets/brand/build-app-icons.mjs` before
`electron-builder`), so a build regenerates them. It needs `sharp` at the
workspace root, which upstream already relies on.

The star mark in 0002 is a plain geometric star that matches the brand spec
(700 viewBox, `stroke-width` 50, round joins). **Design must approve or replace
it** before we ship: it is a placeholder, not our approved identity.

## 5. What the launcher must change to install our build (stage 2, not done)

1. `DESKTOP_RELEASE_LATEST` → our feed (owner/repo from ccocks), and the asset
   suffix table → `Star-Desktop-Setup-*-<arch>.exe`, `Star-Desktop-*-<arch>.dmg`,
   `Star-Desktop-<arch>.AppImage`, `*-amd64.deb`.
2. `APP_NAME` → `Star Desktop`; probes gain `%LOCALAPPDATA%\Programs\Star
   Desktop`, `~/Applications/Star Desktop.app`, `~/bin/star-desktop.AppImage`,
   `star-desktop.desktop`, `Star Desktop.lnk`.
3. One-time migration: if Paseo is ours to remove, run its uninstaller silently,
   copy the old app-data folder to the new one once, then install ours. Stop and
   log if the uninstall fails, so two daemons never fight for port 6767.
4. Keep `~/.paseo` and `PASEO_HOME` as they are, so the Star ACP provider entry
   survives the switch.
5. Log and error text: drop "(Paseo)" and the "wired into Paseo" wording.
6. `star paseo` stays as the command name and the core is not touched.

## 6. What I need from ccocks

1. **Licence** — is a rebranded Apache-2.0 redistribution cleared with upstream?
   (Do not assume from the README.)
2. **Feed** — is the desktop feed `GenLabsAI/star` releases or a separate public
   repo? Blocks patches on `publish`, `RELEASE_DOWNLOAD_BASE_URL` and the
   launcher's source URL.
3. **URLs** — our docs URL (the patch uses
   `https://github.com/GenLabsAI/star/tree/main/docs` as a stopgap), our support
   address for the `deb`/`rpm` maintainer field, and our site for `homepage`.
4. **The mark** — approve the placeholder star, or give me the real art.
5. **Internals** — do `~/.paseo`, `PASEO_HOME`, `paseo://` and the `paseo` CLI
   stay forever, or become a later rename?
6. **Relay** — disable remote pairing, keep Paseo's relay, or host our own?
7. **Signing** — Apple Developer ID and a Windows certificate, or ship unsigned?
