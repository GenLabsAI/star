# Unread badge and mark-seen proof

This folder holds the unread-badge proof for the Go client, the Desktop patch
and the missing GenlabsAPI routes.

## What the badge does now

- The account unread list (`GET /deca/v1/threads/unread` with
  `X-Star-Device-Id`) drives `unread_count` in the Watchtower snapshot.
- Watchtower shows an unread dot/pill on each finished card with new activity
  and an `N unread` count chip in the header. It is still one canvas with no
  page numbers.
- Opening a thread in Star Desktop (`TeamThreadScreen`) sends
  `POST /deca/v1/threads/<id>/seen` with the shared device id and
  `{ "device_id": ..., "seen_at": <RFC3339> }` only when the route, app, page
  and window are all in front. Sends are throttled to one per 10 s with one
  trailing call. The other device's unread state is not touched.
- Opening thread A cleared A's badge and count; thread B stayed unread. On a
  burst of 4 activities while thread B was open, the client sent 2 mark-seen
  calls 10 s apart (one leading, one trailing) and the final unread count was 0.

## Screenshots (`png/`)

| File | What it shows |
| --- | --- |
| `01-two-unread-badges.png` | Watchtower after activity on two threads: `2 unread` chip and a dot on both cards. Two old finished threads have no dot. |
| `02-second-device-open-keeps-badge.png` | After device B marks thread A seen: device A still shows both dots and `2 unread`. Device B's own unread count went to 1. |
| `03-thread-open-sends-mark-seen.png` | Thread A open in the normal team thread view. The stub log shows the Desktop `POST /deca/v1/threads/thread-watch-a/seen` with `device-a` and a `seen_at` time. |
| `04-open-cleared-its-badge.png` | Back on Watchtower: `1 unread` chip, no dot on thread A, dot still on thread B. The account unread list for device A is only thread B. |
| `05-thread-open-throttled.png` | Thread B open while four new activities are added. The UI stays on the thread; the throttle sends only the trailing call. |

## What was real and what was a stub

Real and built from this branch:

- Go client half and Watchtower snapshot (`internal/threads`, `internal/watchtower`):
  `UnreadThreads`, `MarkThreadSeen`, `EnsureDeviceID`, account unread count and
  per-device seen state. `logs/watchtower-snapshot-two-unread.json` is a real
  `star watchtower --json` snapshot with `unread_count: 2`, two `seen:false`
  rows and two `seen:true` old rows.
- Star Desktop web UI built from `getpaseo/paseo` v0.20.2 (`6d9c2f71`) with
  patches `0001` through `0027` applied, served by the real `stard` daemon
  (`PASEO_WEB_UI_ENABLED=true`) in headless Chromium at 1500x950. No fixture
  data is injected into React.
- The real daemon `markSeen` action and the real `TeamThreadScreen` throttle
  and focus/visibility checks. The browser reported `hasFocus: true`,
  `visibility: "visible"`.

Local stand-in only: `scripts/fake_account.mjs` stands in for GenlabsAPI. It
serves the existing thread routes and the two missing routes
(`GET /deca/v1/threads/unread`, `POST /deca/v1/threads/<id>/seen`) with a
per-account, per-device seen map and first-look baseline. The two threads'
activity is created through its control route (`POST /__proof/activity`), not
by a real cloud turn. The second device was driven by a real contract call with
`X-Star-Device-Id: device-b`, not by a second full Desktop window.

## Live API probe (`logs/live-probe.txt`)

Run on 2026-12-27 against `https://api.genlabs.dev` with the test account
(credentials were not logged):

- `GET /deca/v1/threads`: HTTP 200, 111 threads.
- `GET /deca/v1/threads/unread`: HTTP 500
  `{"code":"internal_error","error":"Could not read the thread"...}`. The
  request falls through to `GET /deca/v1/threads/<thread_id>` with id `unread`.
- `POST /deca/v1/threads/<real id>/seen`: HTTP 404 `RES_001`.

So the live badge cannot be driven yet: GenlabsAPI has neither route. The
client sends mark-seen, tolerates a missing route, and shows no untrusted badge.

## What GenlabsAPI still needs

A client caller and a real backend route must agree on this contract:

- `POST /deca/v1/threads/<thread_id>/seen`
  - Header `X-Star-Device-Id: <device id>`.
  - Body `{"device_id": "<same id>", "seen_at": "<RFC3339>"}`.
  - Stores the seen point per account + device + thread (keep the newest
    `seen_at`; ignore timestamps in the future or clamp them).
  - Checks the caller can read the thread. Returns 200 `{"ok": true}` (201/204
    are also accepted by the client).
- `GET /deca/v1/threads/unread`
  - Header `X-Star-Device-Id: <device id>`.
  - Returns `{"count": N, "threads": [{"thread_id": "...",
    "last_activity_at": "...", "seen_at": "..."}]}`.
  - Lists only threads with new activity after the device's seen point. A
    device's first look establishes a baseline so old threads are not unread.
  - The static `/threads/unread` route must be registered before
    `/threads/<thread_id>`, or the detail route catches it (the live 500 above).
  - Needs a table/migration for seen points. The current `main` clone has no
    seen/unread route or table.

The client device id is the same file the terminal Watchtower uses:
`<dataDir>/threads/device_id` (`CRUSH_DATA_DIR` or `<cwd>/.crush`), created by
`threads.EnsureDeviceID`. The Desktop daemon reads the same file, or
`STAR_DEVICE_ID` when set.

## What needs ccocks

- Land the GenlabsAPI route and migration above (or assign it to the backend
  owner), then re-run this proof live against the real account.
- Confirm the unread rule for the account route: first-look baseline, which
  thread states count (done/failed/stopped vs active/waiting), and whether team
  or shared threads affect the account unread count.
- Confirm the device id file location and `STAR_DEVICE_ID` override are
  acceptable, and whether a future web host should use its own device id.
- Release decision for the Desktop patch (`0027`), which is not merged to
  `main` and not released.

## Reproduce

1. Apply `patches/0001` through `patches/0027` to Paseo `6d9c2f71`, run
   `npm ci --ignore-scripts`, apply Paseo's dependency patches, then
   `npm run build:server` and `npm run build:daemon-web-ui`.
2. Build `star` (`go build -o .proof/star .`) and run the daemon with
   `PASEO_WEB_UI_ENABLED=true`, `PASEO_LISTEN=127.0.0.1:6817`,
   `DECA_AGENT_API_BASE_URL=http://127.0.0.1:4780`, `DECA_SESSION_ID=sid-proof`,
   `CRUSH_DATA_DIR=<data>`, `STAR_DESKTOP_STAR_BIN=<star>`.
3. Run `scripts/fake_account.mjs`, then `scripts/drive_badge.mjs` with
   Playwright and `DAEMON_URL=http://127.0.0.1:6817`. The script writes
   `logs/drive-report.json`, `logs/drive.log`, `logs/fake-account.log` and the
   five screenshots.

## Checks run

- Go: `go build ./...`, `go vet ./...`; tests for `internal/threads`,
  `internal/watchtower`, `internal/ui/dialog` (Watchtower tests) passed.
- Desktop: server vitest `star-teams.test.ts` (9 passed), app vitest
  `watchtower.test.ts` and `thread-seen.test.ts` (10 passed), `build:server`
  and `build:daemon-web-ui` passed, typecheck passed.
- Patch `0027` applies cleanly after `0001` through `0026`.
