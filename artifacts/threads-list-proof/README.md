# Threads list proof (issue #52)

Both Star Desktop and the web app show the same account thread list from the same daemon and GenlabsAPI source.

## Screenshots

- [Web member list](png/01-web-member-list.png)
- [Desktop member list](png/02-desktop-member-list.png)
- [Web member thread](png/member-thread.png)
- [Web member after prompt](png/member-after-prompt.png)
- [Web viewer list](png/viewer-list.png)
- [Web viewer read-only thread](png/viewer-thread.png)

The member list in both apps, in order:

- **Your threads:** `Member local notes` — `active`
- **Shared with you:** `Private notes` — `archived`
- **Team threads:** `[team-public] Fix login timeout` — `waiting for you`; `[team-public] Review cookie patch` — `done`

## What was tested live

- Local GenlabsAPI main `69a65b8` on `127.0.0.1:8000`, with its own local Postgres and local `@local.test` accounts. No production API, no production secrets, no requests to `api.genlabs.dev`.
- Member daemon on `127.0.0.1:6810` and viewer daemon on `127.0.0.1:6811`.
- Web app rendered from the daemon web UI; Desktop rendered the exported app in Electron with its managed daemon on `127.0.0.1:6767`, pointed at the same local GenlabsAPI and member session.
- Member and viewer lists, team markers, opening a team thread, member prompt submission (`POST .../prompt` returned `202`), and viewer read-only state.
- Viewer thread shows `Your role: viewer` and `You can only read this team thread.`

## Checks

- `go build ./...` — passed
- `go vet ./...` — passed
- `GOOS=windows go build ./...` — passed
- Server `star-teams.test.ts` — 8 passed
- App `star-teams.test.ts` — 10 passed
- Typecheck for `@getpaseo/server`, `@getpaseo/app`, `@getpaseo/desktop`, `@getpaseo/client` — passed
- Desktop main build, server build, daemon web UI build, Electron web export — passed
- Patch `0022-unify-thread-list-daemon.patch` applies on top of `0001`–`0021` at Paseo `6d9c2f71`

## Not proved live

- Pressing to answer a waiting question: the local flow needs a connected live runner. The server route and UI code are unchanged from the existing flow; this run only verified the prompt path.
- The full Desktop prompt/answer flow: the Desktop member list and thread open were captured in Electron, but the prompt was submitted in the web member session.

## Re-run notes

Scripts and logs are in `scripts/` and `logs/`. The Desktop run needed local runtime libraries under the scratch directory, Xvfb, and `config.json` in the Desktop managed daemon home with `http://localhost:8081` added to `daemon.cors.allowedOrigins` for the dev app origin. Those scratch files were removed after the run.
