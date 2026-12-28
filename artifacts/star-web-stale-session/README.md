# Star Web stale session after sign-out

Patch: `patches/0032-star-web-session-expired.patch` (next free number, applies
after `0031-mark-seen-and-unread-badge.patch` to Paseo v0.20.2 `6d9c2f71`).

## What changed

- `packages/app/src/hosts/genlabs/auth.ts` (new): one signed-out state store.
  The first 401 marks the session expired, runs the cache-clear handlers once,
  and notifies the sign-in gate. The message shown to the user is
  `Your session expired. Sign in again to open your cloud threads.`
- `packages/app/src/hosts/genlabs/api.ts`: one 401 handler in `requestJson` and
  `streamGenLabsThread`. It clears the stored GenLabs session and API key, then
  routes to the gate. A transient network failure (`fetch` throws) retries once;
  any HTTP response, 401 included, is never retried.
- `packages/app/src/hosts/genlabs/daemon-transport.ts`: clears cached threads,
  runs, questions, timelines, streams, subscriptions and opened-thread state
  when the session ends. A 401 no longer adds a stale thread error row.
- `packages/app/src/runtime/host-runtime.ts` and
  `packages/app/src/runtime/replica-cache/index.ts`: on 401 or a gone sign-in
  state, clear the GenLabs session store, workspace setup, replica cache rows,
  query cache and persisted layout/selection keys, then remove the GenLabs host.
  The replica cache can now clear one host even when it was never active in this
  tab. Unsent drafts in `paseo-drafts` are kept.
- `packages/app/src/hosts/genlabs/star-web-sign-in.tsx`: the gate subscribes to
  the auth state and credential storage. It shows the session-expired wording
  when the session expired, keeps showing the sign-in screen when the sign-in
  state is gone, and shows `Your unsent message was kept. Sign in again to send
  it.` when a draft exists.
- Focused tests: `api.test.ts`, `daemon-transport.test.ts` and
  `star-web-ui.test.tsx`.

## Checks run

- Focused unit tests (Node 24, vitest 4.1.7):

  ```sh
  cd .paseo/packages/app
  npx vitest run src/hosts/genlabs/api.test.ts \
    src/hosts/genlabs/daemon-transport.test.ts \
    src/hosts/genlabs/star-web-ui.test.tsx
  ```

  Result: 3 test files, 29 tests passed. Covered: 401 clears storage and clears
  once, 401 on the stream, no retry on 401, one retry on a thrown network error,
  transport drops cached threads on 401, gate expired wording and kept draft
  text, boot with no sign-in clears cached state, and host removal with 401.
- Patch series apply check: fresh shallow clone of `getpaseo/paseo` tag `v0.20.2`
  at `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`; all 32 patches apply cleanly in
  order (`all_patches_ok=1`, 165 changed paths).
- Star Web rebuild: `npm run build:star-web` in the patched checkout, exit 0.
  Output: `packages/app/dist-star-web`.

## Browser proof

`proof.mjs` serves the rebuilt `dist-star-web` locally on
`http://127.0.0.1:3002` and drives headless Chromium (Playwright 1.58.2, Chromium
145) with `--no-sandbox --disable-web-security` so a page on localhost can read
the real cross-origin 401 from `https://api.genlabs.dev`.

No live Deca session was available in this environment: `.env.local` has
`TEST_SESSION_ID`, but a `GET /deca/v1/threads` with it returned 401. So the
signed-in cached state (workspaces, thread list, open transcript, replica cache)
was warmed through a local Playwright route fixture; after warm-up the route was
removed and every proof request went to the live API `https://api.genlabs.dev`.
No live account rows were changed and nothing was deployed.

All four scenarios passed (`proof-results.json`, `proof.log`):

| Scenario | What the browser proved |
| --- | --- |
| `open-thread-after-signout` | Signed-in cache had 6 replica rows, stale workspace, two thread titles and the transcript. Typed `unsent proof message` in the composer. Removed the Deca cookie (sign-out), clicked the other thread: one live `POST /deca/v1/threads/thread-proof-1/wake` returned 401, no retry, gate appeared with the session-expired wording and the unsent-text notice. Gate DOM had no stale thread/workspace/transcript text, replica rows went to 0, stored session and layout keys were gone, draft text survived. |
| `reload-after-signout` | Same warmed cache, removed the Deca cookie and reloaded. Live `GET /deca/v1/threads` returned 401; gate appeared, replica rows 0, no stale rows or text, stored session gone. |
| `stale-cookie-401` | Kept a stale `sessionid=stale-session` cookie, reloaded: the browser sent `Cookie: sessionid=stale-session` on the live `GET /deca/v1/threads`, got 401, and cleared the cache and session to the gate. |
| `signin-state-gone` | Warmed cache, cleared cookie and removed `star.genlabs.session_id` (sign-in state gone), reloaded: gate showed the normal sign-in copy (no expired wording), replica rows 0, no stale rows, and no account request was sent. |

Screenshots:

- `01-signed-in-cached.png` — warmed signed-in state with cached rows and transcript.
- `02-signout-open-thread-gate.png` — after sign-out and opening a thread (expired wording + kept draft notice).
- `03-signout-reload-gate.png` — after sign-out and reload.
- `04-stale-cookie-gate.png` — stale cookie 401 path.
- `05-signin-state-gone-gate.png` — no sign-in state on load.

## What is not proven

- The full live Deca sign-in redirect and a real signed-out browser session were
  not exercised because no valid Deca test session is in this environment. The
  401 responses and cookie handling are live; the pre-401 cached state was
  seeded with a local fixture.
- The Electron desktop app was not rebuilt. Only the Star Web static build and
  the focused unit tests were run.

## Repeat

```sh
# 1. Fresh Paseo checkout and patch series
git clone --depth 1 --branch v0.20.2 https://github.com/getpaseo/paseo.git .paseo
cd .paseo && git checkout 6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6
for p in ../patches/00*.patch; do git apply "$p"; done
npm ci && npm run build:star-web

# 2. From the repo root, serve dist-star-web and run the four browser scenarios.
#    Needs Playwright Chromium and its system libraries (see proof.log env).
node artifacts/star-web-stale-session/proof.mjs
```
