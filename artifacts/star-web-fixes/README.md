# Star Web fixes: one clean patch series

Branch: `fix/star-web-fixes`, created from `release/jan1-candidate` at
`ab39aa875de1a8b922f4c061ff5e489256bf2668`.
Upstream base: `getpaseo/paseo` commit
`6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6` (v0.20.2).

## Remote check

- `origin/main` = `f1d8554e5e58e5dd820260649ca5a16e6dbb8809`.
- `origin/release/jan1-candidate` = `ab39aa875de1a8b922f4c061ff5e489256bf2668`.
- All four fix branches exist on origin, each one commit above the candidate:
  - `fix/star-web-providers-patch` (`5a80e84a8`)
  - `fix/star-web-no-wake-on-open` (`ca2002a65`)
  - `fix/star-web-stale-session` (`60beec451`)
  - `fix/session-list-own-threads` (`55aac1a35`)
- No rpm branch exists on origin. Its claimed patch number `0032` was not
  available to merge, so no rpm change is in this series. The number `0032`
  is now used by `0032-star-web-no-wake-on-open.patch`.

## What came in from each branch

- `fix/star-web-providers-patch`: updated
  `patches/0025-star-web-genlabs-host.patch` (provider snapshot for `Star`
  with `GPT-5.2` and `Gemini 3.1 Flash Lite`, workspace multiplicity and cloud
  thread creation through `POST /deca/v1/threads` with `source: "cloud"`),
  its earlier proof folder `artifacts/star-web-providers-patch/`.
- `fix/star-web-no-wake-on-open`: patch
  `0032-star-web-no-wake-on-open.patch` (open a thread with reads only, no
  wake or prompt; a current `local: true` run is read-only in the browser),
  its proof folder `artifacts/star-web-no-wake-on-open/`.
- `fix/star-web-stale-session`: patch
  `0033-star-web-session-expired.patch` (401 handler clears cached account
  state and shows the sign-in gate, keeps unsent draft text, retries once
  only for a network failure), its proof folder
  `artifacts/star-web-stale-session/`.
- `fix/session-list-own-threads`: patch
  `0034-session-list-own-threads.patch` plus the Go TUI/session-list changes
  under `internal/threads`, `internal/ui/dialog`, `internal/ui/model` and
  `internal/workspace` (with tests), and its proof folder
  `artifacts/session-list-fix/`.

## Conflict resolution

The old `0032` patches both touched `api.ts`, `daemon-transport.ts`,
`api.test.ts` and `daemon-transport.test.ts`. The final patches were
regenerated in sequence from staged Paseo trees, so both behaviours survive:

- `api.test.ts`: combined imports and both test blocks (local-run
  read-only/most-recent-run tests from no-wake plus the 401/network retry
  tests from session-expired).
- `daemon-transport.ts`: `openThread` (no wake on open) stays, and the
  session-expired 401 early return is added to the
  `handleFetchAgentTimeline` catch block. The cloud-provider snapshot and
  workspace/agent creation handlers from 0025 are unchanged.

The temporary merge tree was byte-identical to the staged tree used to
generate the final patches.

## Final patch list

| Number | Patch |
| ------ | ----- |
| 0001 | `0001-desktop-package-branding.patch` |
| 0002 | `0002-brand-mark-and-app-icons.patch` |
| 0003 | `0003-app-ui-strings-and-links.patch` |
| 0004 | `0004-skip-first-run-setup.patch` |
| 0005 | `0005-star-is-the-flagship.patch` |
| 0006 | `0006-cloud-host.patch` |
| 0007 | `0007-hide-tailscale-claude-theme-and-terminal-profiles.patch` |
| 0008 | `0008-import-past-star-conversations.patch` |
| 0009 | `0009-account-area-and-star-help-links.patch` |
| 0010 | `0010-star-url-scheme.patch` |
| 0011 | `0011-stard-cli-and-service.patch` |
| 0012 | `0012-relay-off-by-default.patch` |
| 0013 | `0013-our-feed-and-package-metadata.patch` |
| 0014 | `0014-docs-links-stay-upstream.patch` |
| 0015 | `0015-web-manifest-branding.patch` |
| 0016 | `0016-cli-help-branding.patch` |
| 0017 | `0017-empty-state-wording.patch` |
| 0018 | `0018-scheme-classification.patch` |
| 0019 | `0019-windows-install-identity.patch` |
| 0020 | `0020-exact-fork.patch` |
| 0021 | `0021-star-teams.patch` |
| 0022 | `0022-unify-thread-list-daemon.patch` |
| 0023 | `0023-session-search.patch` |
| 0024 | `0024-watchtower-screen.patch` |
| 0025 | `0025-star-web-genlabs-host.patch` (providers + cloud create) |
| 0026 | `0026-cloud-failed-state.patch` |
| 0027 | `0027-star-local-run-readonly.patch` |
| 0028 | `0028-new-user-copy.patch` |
| 0029 | `0029-desktop-executable-names.patch` |
| 0030 | `0030-unsigned-release-build.patch` |
| 0031 | `0031-mark-seen-and-unread-badge.patch` |
| 0032 | `0032-star-web-no-wake-on-open.patch` |
| 0033 | `0033-star-web-session-expired.patch` |
| 0034 | `0034-session-list-own-threads.patch` |

`patches/README.md` lists every row with a one-line description.

## Series apply check

Two fresh clones of `getpaseo/paseo` at
`6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`:

- Checkout 1: **34/34** patches applied in order, exit 0.
- Checkout 2: **34/34** patches applied in order, exit 0.

## Builds and tests

Go (in this repo, Go 1.27.5, `CGO_ENABLED=0`, `GOEXPERIMENT=greenteagc`):

- `go build ./...` -> exit 0.
- `go vet ./...` -> exit 0.
- `GOOS=windows go build ./...` -> exit 0.
- Focused tests, one package at a time:
  - `go test ./internal/threads` -> ok (exit 0).
  - `go test ./internal/ui/dialog` -> ok (exit 0).
  - `go test ./internal/ui/model` -> ok (exit 0).
  - `go test ./internal/workspace` -> ok (exit 0).

Paseo app (in the fully patched checkout with `npm ci`):

- `npm run build:star-web` -> exit 0, **81 files**, **28 MB**
  (`packages/app/dist-star-web`).
- Focused vitest (app config): 6 files, **184 tests passed** (exit 0):
  `src/hosts/genlabs/api.test.ts`,
  `src/hosts/genlabs/daemon-transport.test.ts`,
  `src/hosts/genlabs/star-web-ui.test.tsx`,
  `src/teams/star-teams.test.ts`, `src/teams/thread-seen.test.ts`,
  `src/runtime/host-runtime.test.ts`.
- Focused vitest (server config): 2 files, **9 tests passed** (exit 0):
  `src/server/star-threads/star-teams.test.ts` and
  `src/server/star-threads/star-watchtower.test.ts`.

## Browser proof (local fixture, no live Deca session)

`proof.mjs` serves the rebuilt `dist-star-web` locally and mocks
`https://api.genlabs.dev` with Playwright routes. The cached state and the
API responses are local fixtures, so no live rows were read or changed and no
deploy was made. Script and raw output: [proof.mjs](proof.mjs),
[proof.log](proof.log), [proof-results.json](proof-results.json).

1. **Provider list populated, cloud create works**
   ([01-provider-list.png](01-provider-list.png),
   [02-cloud-created.png](02-cloud-created.png)):
   the New workspace model menu showed provider `Star` with `GPT-5.2` and
   `Gemini 3.1 Flash Lite`. Clicking Create sent
   `POST /deca/v1/threads` with
   `{"project_key":"github.com/genlabsai/star","source":"cloud"}` and got
   201. No `/wake` or `/prompt` POST followed the create.
2. **Opening a thread never wakes a run; local run is read-only**
   ([03-cloud-thread-open.png](03-cloud-thread-open.png),
   [04-local-thread-readonly.png](04-local-thread-readonly.png)):
   opening the cloud thread and the local thread sent only
   `GET .../threads/<id>?events=200`, `GET .../question`,
   `GET .../state` and `GET .../stream`; zero POST requests and zero wakes
   were recorded by the fixture. The local-run thread showed the visible
   notice `Read-only here. This run is local and was started on another
   device. Only the device that started it can prompt, answer, or stop it.`
   and its prompt composer was absent (0 visible prompt inputs).
3. **401 clears cached state and shows the sign-in gate**
   ([05-signed-in-cached.png](05-signed-in-cached.png),
   [06-401-sign-in-gate.png](06-401-sign-in-gate.png)):
   with a cached session, 7 IndexedDB replica rows and an unsent draft typed
   into the composer, the fixture was switched to 401 and the page reloaded.
   The sign-in gate appeared with
   `Your session expired. Sign in again to open your cloud threads.` and
   `Your unsent message was kept. Sign in again to send it.`, the stored
   session was removed, `workspace-layout-state` was gone, the stale thread
   rows and transcript were gone, IndexedDB replica rows dropped from 7 to 0,
   and the draft text stayed in `paseo-drafts`. No retry loop happened; the
   no-retry-on-401 and one-network-retry rules are covered by the vitest
   tests in `api.test.ts` and `daemon-transport.test.ts` (the two boot
   `/threads` reads are the app's normal parallel subscribers, present on a
   clean load too).

Reproduce the browser proof (paths assume the patched build and a
Playwright Chromium):

```sh
node artifacts/star-web-fixes/proof.mjs
```

Set `STAR_PASEO_DIR` or `STAR_WEB_DIST` to point at another patched checkout.
The script mints no secrets and uses no live account.
