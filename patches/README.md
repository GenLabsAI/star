# Star Desktop patches

Branding patches for the pinned upstream app, `getpaseo/paseo` **v0.20.2**
(commit `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`,
<https://github.com/getpaseo/paseo/releases/tag/v0.20.2>).

Read `docs/star-desktop-rebrand.md` first. It has the inventory, the verdict for
each item, and the questions only ccocks can answer. `docs/star-desktop-stage2.md`
covers what the app does on first open, what Cloud does today, the connect
timeout, and what is still missing. `docs/star-desktop-stage3.md` covers the
hidden features and the flags that bring them back. `docs/star-desktop-stage4.md`
covers the past Star conversations, the store it reads and the import.
`docs/star-desktop-stage5.md` covers the account area, why it is behind a flag,
and the Star help links.

## Apply

```sh
git clone https://github.com/getpaseo/paseo.git paseo
cd paseo
git checkout 6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6
for p in ../star/patches/00*.patch; do git apply "$p"; done
```

## Files

| Patch | Group |
| ----- | ----- |
| `0001-desktop-package-branding.patch` | Product and executable name, artifact names, Linux vendor and window class, protocol label, app name, window title, context-menu text |
| `0002-brand-mark-and-app-icons.patch` | Star mark, icon generator, Icon Composer document layer, in-app logo |
| `0003-app-ui-strings-and-links.patch` | 504 product-name strings across 10 locales, splash and issue links, community link, diagnostics title |
| `0004-skip-first-run-setup.patch` | First open starts past the appearance / providers / projects / orchestration / phone wizard |
| `0005-star-is-the-flagship.patch` | Star is first in the provider registry, reads as the product's own agent, and titles the page Star Desktop |
| `0006-cloud-host.patch` | The host picker has exactly two rows, this machine and Cloud; Cloud starts a real Star cloud session through the desktop bridge |
| `0007-hide-tailscale-claude-theme-and-terminal-profiles.patch` | One flag file, `packages/app/src/feature-flags.ts`, hides Tailscale, the Claude theme, and terminal profiles; all three stay in the code and come back by flipping a flag |
| `0008-import-past-star-conversations.patch` | Imports Star's `crush.db` conversations as read-only Paseo threads once per machine, keeps them out of Star's files, lists them in History with title, folder and last-used time, and marks a folder that is gone |
| `0009-account-area-and-star-help-links.patch` | Adds a Settings > Account area behind a flag that is off, says "Not signed in" with the missing GenLabs profile data, and points the Settings help links at Star docs and releases instead of `paseo.sh` |
| `0010-star-url-scheme.patch` | `paseo://` becomes `star://` in the protocol, the desktop bundle origin, the installer protocol registration and the tests |
| `0011-stard-cli-and-service.patch` | CLI binary, shims and packaged names become `stard`; the desktop starts `stard daemon run` and supervises it |
| `0012-relay-off-by-default.patch` | Relay defaults off, pairing offers default off, and a `relayPairing` feature flag hides the pairing UI |
| `0013-our-feed-and-package-metadata.patch` | Release feed, download URL, Linux maintainer and homepage point at GenLabsAI/star and deca.genlabs.dev |
| `0014-docs-links-stay-upstream.patch` | Help/About and settings docs links stay on the Paseo docs site, as decided |
| `0015-web-manifest-branding.patch` | Web app manifest and iOS web-app title say Star Desktop |
| `0016-cli-help-branding.patch` | `stard --help` says Star Desktop CLI; onboarding, pairing and hub commands hidden from help |
| `0017-empty-state-wording.patch` | Empty workspace cards say Setup Star and Open a Star session |
| `0018-scheme-classification.patch` | Link classification uses `STAR_LINK_SCHEME` everywhere |
| `0019-windows-install-identity.patch` | The Windows installer's Start Menu name, uninstall name, publisher (through `win.signtoolOptions`), link location and stale Paseo entry cleanup are pinned to Star Desktop, so no default and no old entry can put Paseo in the menu |
| `0020-exact-fork.patch` | Fork in a new tab is an exact copy for Star: the app asks the daemon, the daemon calls Star's ACP `session/fork` and opens the copy, and other providers keep the summarised draft |
| `0021-star-teams.patch` | Star Desktop teams: list teams, open a team's projects and threads, open a team thread in a chat view with team name and role, read-only viewer note, team sessions marked with the team name in History, plain 403 messages, using the same `/deca/v1` account routes as the terminal client; all team management stays on the website |
| `0022-unify-thread-list-daemon.patch` | One account thread list for Star Desktop and the web app: the daemon owns the GenlabsAPI call (`threads` action), both clients read fixed sections (`Your threads`, `Shared with you`, `Team threads`) in one order with shared state words, and the Desktop-only IPC bridge is removed |
| `0023-session-search.patch` | History search also matches Star's message text: the desktop main process runs `star session search <words> --all --json`, and hits show the time, the session title and one line around the match; a hit the app already imported opens that thread, any other hit opens `star session show --json` read-only |
| `0024-watchtower-screen.patch` | Watchtower screen in Star Desktop: a sidebar row and one canvas of live session cards by state (light and dark), a waiting question on the card that opens the session in the normal chat view, pan beyond one screen without page numbers, and opening a session in the normal chat view; inline answers and the unread badge stay in the code behind flags; the daemon relays `star watchtower --json --watch` and attaches local agent ids |
| `0025-star-web-genlabs-host.patch` | Star web host transport: the Paseo app talks to GenLabs API instead of a local daemon (Deca sign-in, account threads as Paseo agents, wake on prompt, SSE thread stream, prompt, answer, cancel, idle/stop-time labels and banner), provider snapshot for `Star` with `GPT-5.2` and `Gemini 3.1 Flash Lite`, workspace multiplicity and cloud thread creation for New workspace (`POST /deca/v1/threads` with `source: "cloud"`), plus `npm run build:star-web` for a static browser build; the normal Paseo UI is reused unchanged, Watchtower is untouched |
| `0026-cloud-failed-state.patch` | Failed cloud runs stay failed in the terminal, Desktop and web: the hub state exposes `failure_reason`, the Desktop daemon transport maps `failed`/`error` state to an error with that reason, and the terminal keeps a failed run out of the active state |
| `0027-star-local-run-readonly.patch` | Star Desktop shows a local run started on another device as read-only: reads `local` and `device_id` on thread runs, hides prompt and answer controls, and shows the one-line local read-only notice instead of the team permission notice |
| `0028-new-user-copy.patch` | Plain first-day text on Star Desktop and Star web: raw 402 credit errors, setup failures and network errors become one sentence; no-credit text names the credits page; empty thread/team wording matches the terminal; Failed and Stopped status words match the website |
| `0029-desktop-executable-names.patch` | The packaged-app smoke helper looks for `Star Desktop`, not `Paseo`, and its Linux check expects `star-desktop.desktop` |
| `0030-unsigned-release-build.patch` | Turn off macOS signing and notarization in `electron-builder.yml` (`identity: null`, `notarize: false`) so release jobs need no Apple secrets; releases are unsigned by decision |
| `0031-mark-seen-and-unread-badge.patch` | Desktop unread badge on from the account unread count: the daemon gets a `markSeen` action that posts `POST /deca/v1/threads/<id>/seen` with the shared device id and body `{device_id, seen_at}`; the team thread screen sends it only while the route, app, page and window are in front, throttled to one call per 10 s with a trailing call; Watchtower shows card unread badges and an `N unread` count chip from `unread_count`; GenlabsAPI still needs the matching unread/seen routes |
| `0032-star-web-no-wake-on-open.patch` | Star web opens a thread with reads only: the host transport loads the thread snapshot and `GET /threads/<id>/state` without calling `/wake` or `/prompt`; wake stays on prompt send. A current run with `local: true` is read-only in the browser (another device): pending permissions are hidden, prompt/answer/cancel are refused, and the composer is replaced by the plain local read-only notice. |
| `0033-star-web-session-expired.patch` | Star web ends a stale session: one 401 handler in the GenLabs API layer clears the stored session, workspaces, thread list, open transcript, replica cache and query cache, closes the account streams and shows the sign-in gate with `Your session expired. Sign in again to open your cloud threads.`; a gone sign-in state clears the same caches on boot or when another tab removes it; unsent draft text stays and the gate says it was kept; a transient network failure retries once and a 401 never retries |
| `0034-session-list-own-threads.patch` | Session list shows the user's own threads, and team threads stay hidden until the user asks for them: the terminal shows own threads in the session picker, Star Desktop hides team threads in History by default and adds a toggle to show them, and a local-run thread stays read-only |
| `0035-rpm-package-name.patch` | The rpm package metadata name is `star-desktop`, not the product name with a space, so the rpm package name is valid and stable |
| `0036-star-web-teams.patch` | Star Web answers the `star_threads.request` daemon message in the GenLabs browser host, so the Teams screen and team thread screen read teams, team projects, team threads, thread transcripts, prompts and answers from the same `/deca/v1` account routes with the signed-in session; server visibility and read-only rules apply unchanged, and team management stays on the website |
| `0037-own-model-providers.patch` | Star Desktop and Star Web get an "Add your own model" panel and model picker entry. A signed-in user can save, edit and delete their own provider name, base URL and API key on their GenLabs account, and the account's available models appear in the picker without a restart; a saved provider with no models still gets one picker entry under its own name, and picking an own-provider entry sends its provider id with the wake and prompt so the run uses that provider's base URL and key. All scopes and the panel share one in-flight-deduplicated available-models request through the query cache, which is refreshed once after a save or delete. Keys stay in the form only for the submit call |
| `0038-clear-star-web-signin-params.patch` | Star Web sign-in handoff removes `session_id` and `state` (and `error` / `error_description`) from the address with a history replace as soon as the session is stored, keeps the path, other query parameters and hash, and does not reload; stale parameters are also removed when the stored session is already present or the handoff fails, and a failed handoff shows `Sign-in did not finish. Sign in again.` with the sign-in button; the session id is never logged |
| `0039-history-star-web-account-threads.patch` | Star Web History lists the account's cloud and project threads, newest first, with title and last activity, and opens one when clicked the same as the sidebar: the GenLabs web host answers `fetch_agent_history_request` with the account thread list instead of an empty list; History shows a thread that is both a local session and an account thread once, and team threads stay hidden from History until the user turns on Show team threads |
| `0040-star-web-landing.patch` | Signed-out Star Web shows a simple landing page on `/star` and on any `/star/*` route: the Star name, one line that says what Star does, a Sign in button that starts the existing Deca sign-in flow and returns to the page the visitor asked for, and Docs and Download links; a sign-in handoff, a failed handoff, an expired session and a signed-in visitor keep the existing screens unchanged |
| `0041-star-web-live-fixes.patch` | Star Web live fixes: Schedules answers `schedule/list`; New workspace returns a creation snapshot so Create navigates and shows the prompt, and a prompt failure shows once plainly without glued text; direct and reloaded thread URLs stay on the thread instead of opening open-project; the sidebar has Sign out, which clears the session and returns to `/star`; Watchtower shows cloud threads; local-only project tiles and actions are hidden on the web; a failed stream clears the running stop timer; Teams hides the personal Your threads section; the deprecated Apple web-app meta tag is replaced |
| `0042-star-web-owner-fixes.patch` | Star Web owner fixes: Add files keeps file bytes in browser IndexedDB and the GenLabs transport folds uploaded text/code files and linked GitHub issues or PRs into the cloud prompt instead of waiting for a missing `file.upload.request`; Add issue or PR answers `forge.search.request` and `github_search_request`, searches GitHub when the account GitHub link reports connected, and shows a plain "GitHub is not connected" message pointing to Deca Chat settings instead of silent empty results; New workspace on web shows only Star Chat and forces the chat launch target; the dictation control is hidden and marked not ready on web; Import Session entry points and sheet are hidden on web; the landing page uses `overflow: scroll` to match React Native types |
| `0045-star-logo-desktop-icons.patch` | Star Desktop icons use the owner's gold sunburst ring on dark charcoal: the padded `star-sunburst.svg` mark, the desktop branch of the icon generator (the same generator still drives the other platforms), and the Icon Composer tile fill; all desktop icon sizes regenerate from this mark with `node assets/brand/build-app-icons.mjs` |

## Kept on purpose

`PASEO_HOME`, `~/.paseo`, `PASEO_*`, port 6767 and `paseo.json` hold user state
or an upstream format, so they keep their names. `appId: sh.paseo.desktop` is
kept as the upgrade identity: our installer can replace the old app in place,
with one app and one shortcut. It is not shown to the user. The npm package
names `@getpaseo/*` and the IPC channel prefix `paseo:` are internal too.

No name a user reads may say Paseo. `launcher/tests/desktop_naming.rs` replays
these patches and fails if the product name, executable, Start Menu name,
uninstall name, publisher or installer file name says otherwise.

Still needed before a release:

- Icon binaries (`icon.icns`, `icon.ico`, the PNGs): regenerate with
  `node assets/brand/build-app-icons.mjs`. The desktop build script runs it.
- The placeholder star mark: our designers must approve or replace it.
- Live-account check of the Star web host transport: `patches/0025` talks to
  `api.genlabs.dev` and needs a real Deca sign-in to confirm the wake response
  envelope, the `sessionid` cookie behavior on `genlabs.dev/star`, and the Deca
  auth redirect allowlist for the public `/star` page. Local stand-in tests
  cover the request/response flow.
- Live-account check of the own model provider screens: `patches/0037` calls
  `/deca/v1/model-providers` and `/deca/v1/models/available` and needs a real
  Deca sign-in to confirm the response shapes and the decrypted-key path. Local
  stand-in tests and a headless browser run cover the request/response flow.
- Signing: none, by decision. Patch `0030` disables the macOS signing and notarization hooks, so the release build needs no Apple secrets.
