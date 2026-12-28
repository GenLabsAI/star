# Star Web: no wake on open, local runs read-only

Branch: `fix/star-web-no-wake-on-open` (created from `release/jan1-candidate` at `ab39aa87`).
Base upstream: `getpaseo/paseo` commit `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`.
New patch: `patches/0032-star-web-no-wake-on-open.patch` (next free number after 0031).

## What changed

- `packages/app/src/hosts/genlabs/local-run.ts` (new): `isLocalRunReadOnly(run)`,
  `currentRun(runs, runId)`, `LOCAL_RUN_READ_ONLY_MESSAGE`, and
  `GENLABS_LOCAL_READ_ONLY_LABEL`.
- `packages/app/src/hosts/genlabs/api.ts`: `GenLabsRun` keeps `local` and `device_id`
  from the API (and from normalized runs).
- `packages/app/src/hosts/genlabs/daemon-transport.ts`:
  - Replaced wake-on-open with `openThread`, which loads the thread snapshot and
    `GET /deca/v1/threads/<id>/state` only. No `/wake` and no `/prompt` on open.
  - `wakeForPrompt` stays in the prompt path; wake is called only when a prompt is sent.
  - A current/newest run with `local: true` is read-only in Star Web (a browser is
    treated as another device): pending permissions are omitted, `sendAgentMessage`,
    permission answers and cancel are refused with the read-only message, and the
    agent gets `star.genlabs.local_readonly = "true"`.
- `packages/app/src/panels/agent-panel.tsx`: when the local read-only label is true,
  the stream is marked `readOnly` and the composer is replaced by a plain notice box
  (`testID="genlabs-local-read-only"`):
  "Read-only here. This run is local and was started on another device. Only the
  device that started it can prompt, answer, or stop it."
- Tests updated in `packages/app/src/hosts/genlabs/daemon-transport.test.ts` and
  `api.test.ts`: open uses 0 wakes/prompts, state GET does not wake, prompt wakes once,
  and a local-started thread is read-only (label, no pending permissions, send refused,
  no `/prompt` or `/wake`).

### Go TUI and Star Desktop

- Go TUI already enforces the local-run rule: `internal/ui/model/cloudthread.go`
  has `hubLocalRunReadOnly` (compares `run.DeviceID` with this machine's
  `LocalDeviceID`), `hubCanPrompt`, and the local read-only notice; it has no wake
  call on thread open (`internal/cloud` has no wake route). No Go change was needed.
- Star Desktop already marks own local rows `local, read-only` and hides prompt and
  answer controls (patch `0027-star-local-run-readonly.patch`). No Desktop change was
  needed.

## Verification

- All 32 patches (`0001`..`0032`) apply cleanly to a fresh Paseo `6d9c2f71` checkout:
  `for p in patches/00*.patch; do git apply "$p"; done` -> exit 0, 32 patches.
- `cd .paseo-build && npm run build:star-web` -> exit 0, rebuilt
  `.paseo-build/packages/app/dist-star-web` (see `build.log`).
- Focused unit tests:
  - `npx vitest run packages/app/src/hosts/genlabs/api.test.ts packages/app/src/hosts/genlabs/daemon-transport.test.ts` -> 17 tests passed.
  - `cd packages/app && npx vitest run src/hosts/genlabs/star-web-ui.test.tsx src/teams/star-teams.test.ts` -> 16 tests passed.

### Live browser proof

Setup: rebuilt Star Web served locally on `http://127.0.0.1:8899` by
`serve_star_web.py` (static SPA plus same-origin `/deca/` proxy to
`https://api.genlabs.dev`); real headless Chromium via Playwright, signed in with the
existing `DECA_API_KEY` from `.env.local` (never printed). Script: `browser_proof.mjs`;
raw log: `browser-proof.txt`; machine-readable: `browser-proof.json`.

Local-started thread `02bbcd5c-e2b1-4c54-876c-3f225e89a098`:

- Runs before open (live `GET /deca/v1/runs`):
  `3d147620-02f2-4d7a-a443-10b832fee546`, `local: true`, `state: done`.
- Browser requests after opening the tab: only
  `GET /threads/<id>?events=200`, `GET .../question`, `GET .../state` (x2),
  `GET .../stream`. No `POST /wake`, no `POST /prompt`, no POST at all.
- Runs after open: identical list (`3d147620...`, `local: true`, `state: done`);
  no new run was created.
- UI: visible notice `genlabs-local-read-only` with the read-only sentence; visible
  prompt input count 0 (composer replaced). Screenshot: `01-local-thread-read-only.png`.

Cloud thread `052ba05e-05a0-466a-a9a9-5d4293715153`:

- Opening the tab sent only GETs (snapshot, question, state, stream); no `/wake` or
  `/prompt`; runs list unchanged before/after open; no read-only notice; composer
  visible. Screenshot: `02-cloud-thread-open.png`.
- Live prompt proof recorded in `cloud-prompt-proof.txt` and
  `03-cloud-thread-prompted.png`: after typing "Reply with one word: ok" and pressing
  Enter, the browser sent `POST .../wake` -> `200` (created cloud run
  `236d6a33-75b7-4795-8822-ca745445df35`, `local:false`), then
  `POST .../prompt` -> `202` accepted. The run completed and the assistant replied
  "ok". Only one live prompt was sent; no retry was made.

Live rows: no live rows were deleted or cleaned up. The prompt proof created the one
cloud run above on thread `052ba05e`; the local-started test thread was not changed.

## Reproduce

```sh
set -a; . ./.env.local; set +a
FONTCONFIG_FILE=/tmp/sw/fonts.conf \
LD_LIBRARY_PATH=/tmp/sw/sysroot/usr/lib/x86_64-linux-gnu:/tmp/sw/sysroot/lib/x86_64-linux-gnu \
  node artifacts/star-web-no-wake-on-open/browser_proof.mjs
```

Set `SEND_CLOUD_PROMPT=1` to send another live cloud prompt (off by default because one
prompt proof was already recorded). The server must be running on port 8899 with
`--dir .paseo-build/packages/app/dist-star-web`.
