# Cloud session search proof

These captures show cloud session search working in `star` and in Star Desktop,
against the live route `GET https://api.genlabs.dev/deca/v1/cloud/sessions`
on 16 December 2026. The account `help@genlabs.dev` has 18 cloud threads, and
`q=CLOUD-STEP-TWO` returns 4 real hits from the route (thread ids `c8804044…`,
`e211f693…`, `8a159890…`, `b094abc7…`).

The proof store also has a local session with id `e211f693…` so the duplicate
rule can be seen: the merged list shows 4 rows, one local row and 3 cloud rows,
and the cloud copy of `e211f693…` is dropped.

## star (the TUI and CLI)

| File | What it shows |
| --- | --- |
| `frames/star-tui-cloud-hits.txt` | The search dialog after typing `CLOUD-STEP-TWO`. It shows 4 rows: one local hit (`your message`) and three cloud hits (`cloud text`), plus the note `cloud sessions searched`. |
| `frames/star-tui-cloud-selected.txt` | The cloud row selected after one Down press. |
| `frames/star-tui-cloud-open.txt` | The opened cloud result: a read-only dialog, `Cloud session (read-only)`, with the cloud transcript from `GET /deca/v1/threads/{id}`. |
| `frames/star-tui-after-close.txt` | The search dialog again after closing the read-only view. |
| `frames/star-cli-search-cloud.txt` | `star session search CLOUD-STEP-TWO` text output: 4 matches in 4 sessions. |
| `frames/star-cli-search-cloud.json` | `star session search CLOUD-STEP-TWO --json` output: `cloud.status = "ok"`, 4 hits with `source` local/cloud. |
| `frames/star-cli-show-cloud.txt` | `star session show c8804044-9132-46c7-bf5f-bfd4fcdebd21`: read-only cloud thread transcript when no local session has that id. |

The TUI frames are text captures of the terminal screen made by
`drive_star.py` (a PTY driver with pyte), using the same store.

## Star Desktop (web UI)

| File | What it shows |
| --- | --- |
| `desktop/desktop-search-cloud.png` | History search for `CLOUD-STEP-TWO` in the web UI served by the daemon: 4 matches in "In Star sessions", including the cloud rows with a `cloud` badge and `cloud · star · 4 days ago`. |
| `desktop/desktop-cloud-open.png` | A cloud result opened: the read-only sheet (`Star session`, `cloud · read-only · 4 days ago · star`) with the fetched cloud transcript. |
| `desktop/desktop-search-cloud-nine.png` | Search for `CLOUD`: 9 matches, so more than the old 8-hit limit is shown. |
| `desktop/*.txt` | Text copies of the same screens. |

What was real in the Desktop captures:

- The web UI is the real bundle built from `getpaseo/paseo` v0.20.2
  (`6d9c2f71`) with the repo patches (including the updated
  `patches/0019-session-search.patch`), served by the real `stard` daemon.
- The daemon ran with a fresh `PASEO_HOME`, imported a Star store made by
  `proof/make-star-store.mjs`, and served the app in headless Chromium.
- The Star search rows are real: the page asks its Electron main process via
  `window.paseoDesktop.searchStarSessions` / `readStarSession`. A browser has
  no main process, so the proof stubs that bridge to call
  `artifacts/session-search-proof/desktop/star-bridge-server.mjs`, which runs
  the real `star session search <q> --json --all --limit 50` and
  `star session show <id> --json` commands against the same store and the
  live cloud route.
- Not a captured Electron window: no window chrome, installer or tray.

## How to make the captures again

1. Apply the repo patches to the Paseo checkout (`patches/*.patch` in order)
   and run `npm ci --ignore-scripts`, then `npx patch-package` from the Paseo
   root. Four of Paseo's own dependency patches (`lucide-react-native`,
   `react-native-svg`, `node-pty`, `@opencode-ai/sdk`) sit in workspace
   `node_modules`, so apply those under `packages/app` and `packages/server`
   with `patch -p1 --forward`.
2. Build the web UI with `npx expo export --platform web --clear` in
   `packages/app`, then copy `dist` to
   `packages/server/dist/server/web-ui`; `npm run build:server` must have run.
3. Put a test account session cookie in `.env.local` as `TEST_SESSION_ID`
   (and `DECA_API_KEY`), export it as `DECA_SESSION_ID`, and build `star`
   with `go build -o bin/star ./main.go`.
4. Seed a store (`proof/make-star-store.mjs` +
   `artifacts/session-search-proof/desktop/index-star-store.mjs`, with a local
   copy of one cloud thread if you want to show dedupe), then run the daemon,
   bridge and proxy:
   `PASEO_HOME=… stard daemon run --home …` with `CRUSH_GLOBAL_DATA`
   pointing at the store, `star-bridge-server.mjs 6799`, and
   `preview-proxy.mjs 3030 6767 6799`.
5. Run `artifacts/cloud-search-proof/desktop/capture-cloud-search.mjs` with
   Playwright's Chromium (`PW` = playwright module path, `SHELL_BIN` = headless
   shell binary, `OUT` = output folder). On a machine without system fonts,
   point `FONTCONFIG_FILE` at a fontconfig file that lists the unpacked
   sysroot fonts and `LD_LIBRARY_PATH` at the sysroot libs from
   `fetch-browser-libs.py`.
6. Re-run `artifacts/cloud-search-proof/drive_star.py` for the TUI text
   frames.
