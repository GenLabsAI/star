# Star Web provider, project picker and create fix in patch 0025

Branch: `fix/star-web-providers-patch`, created from `release/jan1-candidate` at `ab39aa87`.
The remote `main` tip is `f1d8554e`; it does not contain this fix either.

## What changed

`patches/0025-star-web-genlabs-host.patch` now builds the fix into the source:

- `packages/app/src/hosts/genlabs/api.ts` adds `createGenLabsCloudThread`, which
  calls `POST /deca/v1/threads` with `{ project_key, source: "cloud" }`.
- `packages/app/src/hosts/genlabs/daemon-transport.ts`:
  - `sendServerInfo` sets `providersSnapshot: true`,
    `workspaceMultiplicity: true` and `creationLifecycle: true`.
  - The `get_providers_snapshot_request` / `refresh_providers_snapshot_request`
    handler returns one provider `Star` with models `GPT-5.2` (default) and
    `Gemini 3.1 Flash Lite`.
  - Adds `workspace.create.request` and `agent.create.request` handlers and
    `handleCreateWorkspace` / `handleCreateAgent`, which create the cloud thread
    and return the workspace and agent. An initial prompt is only sent if one is
    supplied.

No extra patch file was needed. `patches/README.md` was updated to describe the
new 0025 behavior.

## Patch apply check

Two fresh checkouts of Paseo `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6` both
applied all 31 patches (`0001` through `0031`) cleanly: 31/31 each.

## Rebuild and browser proof

Rebuilt the patched tree with `npm run build:star-web` in a fresh checkout of
the 31-patch series. Image size was kept in `/tmp`; the workspace holds only the
report and screenshots.

The build was served locally on `http://127.0.0.1:8787` with a small same-origin
proxy to `https://api.genlabs.dev` (no deploy). The served `index.html` had the
same runtime globals the deployed page injects (`__STAR_WEB_MODE__` and
`__STAR_GENLABS_API_URL__`). The test account's API key was set in browser
localStorage only; no secret is written here or in the page.

Real headless Chromium (Playwright) result:

- The New workspace model menu showed `Star`, `GPT-5.2` and
  `Gemini 3.1 Flash Lite`.
- The project picker listed all five projects: `github.com/genlabsai/opencode-action-harness`,
  `github.com/genlabsai/star`, `local/none/probe`, `local/none/probe-dd` and
  `local/none/workspace`.
- Selecting `GPT-5.2`, project `github.com/genlabsai/star` and clicking Create
  sent `POST /deca/v1/threads` with body
  `{"project_key":"github.com/genlabsai/star","source":"cloud"}` and received
  HTTP 201.
- The new thread `165709e1-0c21-4ec5-8a5b-b9bff7df1019` opened and called
  `POST /deca/v1/threads/{id}/wake`, which returned HTTP 200.
- No prompt was sent (the test account has 0 credits).

## Screenshots and capture

- [00-home.png](00-home.png)
- [01-model-menu.png](01-model-menu.png)
- [02-project-picker.png](02-project-picker.png)
- [03-ready-to-create.png](03-ready-to-create.png)
- [04-after-create.png](04-after-create.png)
- [requests.json](requests.json)

## Follow-up for the owner

- Decide whether `GPT-5.2` and `Gemini 3.1 Flash Lite` are the final model list
  for provider `Star`; prompt acceptance was not tested.
- Clean up cloud test thread `165709e1-0c21-4ec5-8a5b-b9bff7df1019` (created in
  `github.com/genlabsai/star`), including its wake run.
