# Star Desktop — stage 2: no wizard, two hosts, Star first

Issue: [#51](https://github.com/GenLabsAI/star/issues/51), stage 2.
Base: stage 1 (`freebuff/91031a5de1dea287640ee0ec`, `a7755633c`), Paseo pinned at
**v0.20.2** (`6d9c2f71`).

Stage 2 does only the parts that need no decision from ccocks. The licence, the
release feed, the URLs, the art, the internals, the relay and signing are not
touched.

## What a first open now does

1. **No setup wizard.** `packages/app/src/onboarding/internal/onboarding-instance.ts`
   reports setup as completed on every launch. The wizard
   (appearance, providers, projects, orchestration, mobile) cannot open itself.
   It is still reachable on purpose from Settings, and finishing it there is
   still recorded.
2. **Projects are already there.** `star paseo` now seeds Paseo's project
   registry (`$PASEO_HOME/projects/projects.json` and `workspaces.json`) from
   Star's own project list (`~/.local/share/crush/projects.json`). It writes
   only when Paseo has no registry yet, so a list the user owns is never
   rewritten. A project folder that no longer exists is skipped.
3. **The app is the app.** The web page title is "Star Desktop", not "Paseo".
4. **Star is selected.** Star is the only provider a fresh install has, and it
   is first in the provider registry, so a new session uses it without asking.

Threads: there is no account API for past Star threads yet, so the first open
lists the projects and their current workspaces. Past Star sessions are not
imported. That is the missing piece for "projects and threads": it needs a
thread list from the account API (or Paseo's agent storage seeded from Star's
session database).

## The host picker: exactly two entries

`packages/app/src/components/hosts/host-picker.tsx` lists this machine and
**Cloud**, and nothing else. The Add host row and its manage action are gone
from the sidebar picker, so there is no manual host entry.

Cloud is not a dead row:

- `packages/app/src/hosts/star-cloud.ts` holds the session state and calls the
  desktop bridge.
- `packages/desktop/src/features/star-cloud.ts` runs `star cloud session --json`
  and returns the session id and relay URL.
- `star cloud session` (`internal/cmd/cloud.go`) creates or reuses one cloud ACP
  session through Star's own account client
  (`POST /deca/v1/cloud/acp/session`), with the sign-in from `star login`.
- The row shows `Start a cloud session`, then the session id, or Star's own
  reason (`Cloud needs a Star sign-in: run star login`). It never invents a
  connection.

What Cloud does **not** do yet: Paseo hosts are daemons, and the account API
mints an ACP relay session, not a daemon URL. So the session is held and
shown, but Paseo cannot attach to it as a host, and prompts still run on this
machine. Attaching it needs one of: a Star daemon image in the cloud, or an
account API that returns a host endpoint for the session. `star cloud run`
(Star's run path, `RunACPSession`) exists; it is not wired to Paseo's chat.

## Star first, and no "custom provider" wording

- `internal/.../provider-registry.ts` (Paseo) sorts `star` first in
  `buildProviderRegistry`, so every provider and model list leads with it.
- The derived-provider description for `star` is now
  "Star — the agent that ships with this app". Other derived ACP providers keep
  their old description.
- Stage 1 already removed the product name from the desktop package; stage 2
  adds the shared app's page title.

## The connect timeout

Error to fix: `Timed out refreshing Star after 120000ms; pending: initialize`.

The string comes from Paseo's provider-refresh deadline
(`provider-refresh-deadline.ts`): `initialize` is the ACP handshake activity, so
the agent process never answered the handshake within two minutes.

What blocks it: the launcher can download a core **before** it starts one. The
managed layout keeps cores in `~/bin/versions`, but `find_core()` only looked
there and at `~/bin/star-core`. A release bundle keeps `star` and `star-core`
side by side. Started from such a bundle (the desktop shortcut does not run the
managed path), `ensure_core()` found nothing, printed
`First run — downloading the latest Star core`, and downloaded ~150 MB from
GitHub before it spawned a core. No process existed to answer `initialize`
while that ran. A slow or rate-limited link makes that wait longer than the
120 s deadline.

Fix (`launcher/src/update.rs`): `find_core()` now prefers a core that sits next
to the running launcher, after the managed version pointer. Nothing was
re-timed: the 120 s timeout is unchanged.

Measured cold starts with a fresh `--data-dir`, a fresh `HOME`, and the bundle
in `opt/star` while the managed `~/bin` is empty (initialize sent on stdin):

| Build | stderr | initialize answered |
| --- | --- | --- |
| Before (`a7755633c`) | `First run — downloading the latest Star core… Update installed.` | 6.3 s |
| After | *(no download)* | 5.4 s |

Both answers arrived on this machine because the link is fast. I could not make
the network slow or block it here (no root, no network namespace), so the
120 s failure itself was **not** reproduced. What is proven is that the only
network step before `initialize` is now gone.

Still true and not fixed here: the launcher's TUI handshake waits for a
`star-rendered` sentinel that an ACP command never writes. The ACP child answers
anyway, so it is not the timeout, but the launcher process stays alive until
the client kills it. That file is pinned by the splash contract; changing it
needs a deliberate re-pin.

## Proof

Frames are in `proof/` at 2048x1536 (this environment has no local browser with
GTK libraries; the captures are from the cloud browser, so the size is its
window and not 1700x1000).

- `01-first-open.png` — clean profile: no wizard, sidebar with the seeded
  `atlas` and `beacon` projects, Star mark.
- `02-host-picker.png` — the host picker with exactly two rows: the machine and
  Cloud.
- `03-model-list.png` — the new-session model list with Star at the top.

Checks run:

- `go build ./...` — pass
- `go test ./internal/cmd -run 'TestSeedPaseoProjects|TestCloudOptions|TestMachineID|TestCloudSessionResult|TestWritePaseoProvider|TestPaseo'` — pass
- `cargo test --release` in `launcher/` — 53 pass (includes
  `a_bundled_core_beside_the_launcher_is_found`)
- `npm run typecheck --workspace=@getpaseo/desktop` — pass
- `npm run build:daemon-web-ui` (Expo web export) — pass
- Patches 0004–0006 apply in order to the stage-1 tree — pass

## Still missing for a usable desktop

1. **A cloud host transport.** The account API must return a host endpoint, or
   Star must run a daemon in the cloud, before Cloud can hold a Paseo host.
2. **Past threads.** No account or local import of Star sessions into Paseo's
   agent storage yet.
3. **The account surface.** "Signed in to Star" is true in Star's own terms
   (`star login`), but the app shows no account name or avatar; it needs the
   account API to return a profile.
4. **The seven decisions** from stage 1 (licence, feed, URLs, mark, internals,
   relay, signing).
