# Star Desktop search frames

The four pictures in `frames/` show Star Desktop's own History screen, with the
Star search panel at the top, at 1700x1000. They are captures of the web UI the
daemon serves, opened in a headless Chromium.

## What they are

- The app's own UI: the bundle built from `getpaseo/paseo` v0.20.2
  (`6d9c2f71`) with the patches in `patches/` applied, including
  `0019-session-search.patch`.
- Served by the daemon from `packages/server/dist/server/web-ui`, with a fresh
  `PASEO_HOME` and a Star store made by the same store script the issue #51
  proof used.
- The desktop bridge was **stubbed**. The real app asks its Electron main
  process for hits through `window.paseoDesktop.searchStarSessions`. A browser
  has no main process, so the page gets a small stub that calls
  `star-bridge-server.mjs`, which runs the real `star session search <words>
  --json --all` command against the same store. The rows are real; the bridge
  between page and command is not the shipped one.
- Not a captured Electron window. No window chrome, installer or tray is shown.

## The frames

| File | Query | What it shows |
| --- | --- | --- |
| `frames/star-search-checkout.png` | `checkout` | Two hits in "In Star sessions": your message and the agent's answer. Each card carries the part label, the line around the match with the matched word in bold, the session title, and `atlas · 4 days ago`. The cloud note sits under the cards. |
| `frames/star-search-health.png` | `health` | Two hits from one session, and the second excerpt cut with an ellipsis where it is long. |
| `frames/star-search-none.png` | `zzqqxx` | No match: "No session matches that. Try fewer words, or a word you remember." plus the cloud note. |
| `frames/star-search-common.png` | `the and of` | Every word is a common word, so nothing was searched, and the panel says so. |

The Star half of the desktop search draws each hit as a two-line card (excerpt
on top, title and age below). It has no single highlighted row: that is the
terminal list's job. The two-line selected row in the TUI is a separate change;
see `../frames/after-*.png`.

## How to make them again

1. Clone `getpaseo/paseo` at `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6` and
   apply `patches/*.patch` in order.
2. Install only the workspaces the daemon and the app need, without dev
   dependencies to fit on a small disk:
   `npm install --omit=dev --ignore-scripts --include-workspace-root` for
   `@getpaseo/server`, `@getpaseo/app`, `@getpaseo/client`,
   `@getpaseo/protocol`, `@getpaseo/highlight`, `@getpaseo/plugin`,
   `@getpaseo/relay`, `@getpaseo/workflows`, `@getpaseo/builtin-plugins`,
   `@getpaseo/expo-two-way-audio`, `@getpaseo/react-native-enriched-markdown`.
   Then restore what the build needs that was omitted: `zod-aot@0.20.4`,
   the `@types/*` packages, `babel-preset-expo`, and `lucide-react-native`,
   `react-native-unistyles`, `mermaid`, `@legendapp/list` at the versions in
   `package-lock.json`. Apply `patches/*.patch` with `patch -p1`.
3. `npm run build:server` (or `build:lib` and `build:scripts`), then
   `npx expo export --platform web` in `packages/app` with
   `EXPO_NO_TELEMETRY=1`, and copy `packages/app/dist` to
   `packages/server/dist/server/web-ui`.
4. Seed a Star store with `../proof/make-star-store.mjs` from the proof branch,
   run `index-star-store.mjs` so the search index is filled, and start the
   daemon with `--web-ui` and a fresh `PASEO_HOME`.
5. Start `star-bridge-server.mjs` and `preview-proxy.mjs` so the page and the
   bridge share one origin.
6. Run `capture-desktop-search.mjs` with Playwright's Chromium. If the machine
   has no root, `fetch-browser-libs.py` unpacks the shared libraries and fonts
   the browser needs into a sysroot.
