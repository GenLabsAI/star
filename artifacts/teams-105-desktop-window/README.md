# Star Desktop window proof (issue #105)

These two pictures are X11 screenshots of the real Star Desktop window (the
packaged Electron app, not a browser or a helper script). They come from
branch `fix/teams-105-display-fixes`, head `2f67d637`, with patches `0001`
through `0024` applied to Paseo `6d9c2f71`.

## What each picture shows

| File | What is in the window |
| --- | --- |
| `01-teams-non-team-threads.png` | Teams screen with `Your threads` ("Fix build") and `Shared with you` ("Review notes"). Neither row has a team tag. The Team threads section is empty in this run. |
| `02-teams-with-team-thread.png` | Teams screen with the same two rows (still no tag) plus `Team threads` ("[team-public] Ship login fix") and the team `Acme` (role `member`). Only the team thread carries a tag. |

## How they were taken

1. Cloned `getpaseo/paseo` at `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6` and
   ran the repo's apply loop (`git apply`) for `patches/0001` through `0024`.
   All 24 applied cleanly.
2. Ran `npm ci`, `npm run build:app-deps`, `npm run build:server`,
   `PASEO_WEB_PLATFORM=electron npx expo export --platform web` in
   `packages/app`, `node scripts/precompress-assets.mjs packages/app/dist`,
   `npm run build:main --workspace=@getpaseo/desktop`, and
   `npx electron-builder --linux dir --x64` in `packages/desktop` (no signing,
   unpacked Linux x64 app).
3. Started a virtual display with `Xvfb :99 -screen 0 1400x950x24`. Xvfb and
   the X/GTK libraries came from extracted Ubuntu 24.04 `.deb` packages, because
   this box has no root and no display libraries installed.
4. Started the local stand-in API `scripts/fake_api.mjs` (no live account and
   no network to the real API). The daemon read it through
   `DECA_AGENT_API_BASE_URL=http://127.0.0.1:4777` and
   `DECA_SESSION_ID=sid-owner`. `FAKE_MODE=nonteam` returns only the two plain
   account threads; `FAKE_MODE=team` also returns team `Acme` and one
   `team-public` thread.
5. Launched `release/linux-unpacked/Star Desktop` with a fresh `PASEO_HOME`
   and user data, and with `PASEO_ELECTRON_FLAGS="--remote-debugging-port=9222
   --disable-gpu --no-sandbox"`. It loaded `star://app/...` from its own
   bundled `app-dist` and started its bundled daemon.
6. Connected Playwright to the window debug port, clicked the `Teams` sidebar
   row, waited for the list, and saved the picture with ImageMagick
   `import -window root`.

## Build notes

The Linux unpacked build needed two local workarounds that are not in the
patches yet:

- `packages/desktop/scripts/linux-sandbox/index.js` still renames `Paseo` to
  `Paseo.bin`, but the executable is `Star Desktop`. Changed locally to
  `Star Desktop` so `afterPack` can finish.
- `electron-builder` 26.18.0 rejects `win.publisherName` and
  `win.companyName` from patch `0019` at config validation. For the Linux
  build only, a temporary copy of `electron-builder.yml` without those two
  lines was used. The Windows/label identity was not verified.

## What is not covered

- No live GenlabsAPI account, production data or invite flow.
- Not the terminal `/teams` dialog (that proof is in
  `artifacts/teams-105-display-fixes/`).
- Not the packaged installer (AppImage/deb/rpm), auto-update, or Windows/macOS.
