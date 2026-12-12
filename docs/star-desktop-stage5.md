# Stage 5: the account area, and Star help links

Star Desktop shows no user account today. This stage adds the place for one,
shows "Not signed in" until a real record exists, and hides the area behind a
flag that is off by default. It also moves every Paseo help link a user can
reach in Settings to Star.

Patch: `patches/0009-account-area-and-star-help-links.patch` (applies after
`0001`-`0008`).

## What the app has, and what it does not

The desktop app has **no account**. There is no user record in the app or in
the daemon, no signed-in state for a user, and no sign-in flow. Settings lists
"This device", the host, and the app version; the issue plan for #51 says "No
telemetry, no account". A Paseo account shown here would be another product's
account, so there is nothing to show.

The only account in the product is Star's GenLabs account:

- `star login` saves the session to `deca-session.json` in the global config
  directory (`internal/cloud/session.go`): `~/.config/crush` on Linux,
  `%APPDATA%\crush` on Windows, or `CRUSH_GLOBAL_CONFIG`.
- The file holds `session_id` and `saved_at`. It holds no display name, no
  email and no avatar URL.
- The profile that has those fields is `GET /deca/v1/profile` on
  `https://api.genlabs.dev`, the account API `internal/cloud/client.go` already
  calls (`Ping`), with `Authorization: Bearer $DECA_API_KEY` or the `sessionid`
  cookie.
- The app cannot read the session file or call that API. The desktop bridge in
  `packages/desktop/src/features/star-cloud.ts` passes only
  `star cloud session --json`, which is the session, not the profile.

So the display name and avatar have no source in this build. `DECA_API_KEY` in
this workspace answers HTTP 401 for the profile, so even a direct call shows no
real account here.

## The account area

`packages/app/src/screens/settings/account-section.tsx` draws **Account** at the
top of Settings > General:

- a neutral avatar circle with a person icon, because there is no avatar image;
- **Not signed in**;
- "Star Desktop has no account connection yet.";
- "The app cannot read the GenLabs profile for your Star sign-in, so it has no
  name, email or avatar to show."

No name, initials or avatar is invented, and there is no sign-in button: how a
user signs in does not change. Initials are not used because there is no name
to take them from; the neutral icon is the honest placeholder.

The whole section returns `null` while `SHOW_FEATURES.account` is `false`
(`packages/app/src/feature-flags.ts`), so the shipped build has no account area.
When a real profile arrives, the flag comment names what must be added:

- data: display name, email, avatar URL;
- backend: `GET /deca/v1/profile` on `https://api.genlabs.dev`, read with the
  session `star login` saves;
- a desktop bridge to pass that profile to the app, which does not exist yet.

## Star, not Paseo, in the help links

These user-visible links and words moved to Star. The docs base is
`https://github.com/GenLabsAI/star/tree/main/docs`, as in stage 1; release notes
use `https://github.com/GenLabsAI/star/releases`.

| File | Before | After |
| --- | --- | --- |
| `screens/settings/metadata-generation-page.tsx` | `paseo.sh/docs/metadata-generation` | Star docs |
| `changelog/internal/changelog-sheet.tsx` | `paseo.sh/changelog` | Star releases |
| `screens/settings/host-page.tsx` | "Automatically archive clean Paseo workspaces…" | "…clean Star workspaces…" |
| `screens/schedules-screen.tsx` | `paseo.sh/docs/...` | Star docs |
| `screens/project-settings-screen.tsx` | `paseo.sh/docs/...` | Star docs |
| `devices/pair-device-section.tsx` | `paseo.sh/docs/...` (relay, connectivity) | Star docs |
| `devices/tailscale-row.tsx` | `paseo.sh/docs/...` | Star docs |
| `devices/connected-devices-view.tsx` | `paseo.sh/docs/...` | Star docs |
| `agent-skills/index.tsx` | `paseo.sh/docs/...` | Star docs |
| `plugins/gallery/install-sheet.tsx` | `paseo.sh/docs/...` | Star docs |
| `desktop/components/integrations-section.tsx` | `paseo.sh/docs/cli` | Star docs |
| `desktop/components/desktop-updates-section.tsx` | `paseo.sh/docs/configuration` | Star docs |
| `desktop/updates/rosetta-callout-source.tsx` | `paseo.sh/download` | Star releases |
| `components/welcome-screen.tsx` | `paseo.sh` | Star repository |

These keep their Paseo values on purpose, because they are transport or
identity, not help text: `relay.paseo.sh`, `app.paseo.sh` pairing links, the
`paseo://` scheme and `appId`, `PASEO_HOME`, the `paseo` CLI, and internal
action ids such as `paseo/shortcuts-dialog.toggle`. The README lists them as
open decisions.

## Proof

Frames are the daemon's web UI at 1700x1000 in a browser, not the packaged
Electron window: this machine has no display server for a real desktop window.
Frames 12 and 13 were made with `SHOW_FEATURES.account = true` in a local build
only. The committed tree and the shipped bundle keep it `false`, which is what
the flag is for.

| Frame | What it shows |
| --- | --- |
| `proof/12-account-area.png` | Settings > General with the account area at the top: neutral avatar, "Not signed in", and the line that the GenLabs profile is not readable. There is no real name or avatar to show. |
| `proof/13-signed-out.png` | The signed-out state enlarged: "Not signed in", "Star Desktop has no account connection yet.", and the missing-data line |
| `proof/14-settings-no-paseo-account.png` | Settings > About: version, What's new, diagnostics, and Star / Sponsor / Community links. No Paseo account text. |

Frame 12 is the closest honest thing to "a real name and avatar": the source
does not exist, so the frame shows the place that will hold them and says so.

## Checks

- `npx tsgo --noEmit` in `packages/app`.
- `npx vitest run src/i18n/resources.test.ts` — 40 tests, all locale files have
  the new `settings.account.*` keys.
- `npm run build:daemon-web-ui` at the repo root, once with the flag off
  (shipped) and once with it on (for frames 12 and 13).
- `git apply --check` of patch `0009` against a clean v0.20.2 tree with
  `0001`-`0008` applied, and `git apply --check --reverse` against the stage 5
  tree.
- A browser component test for `AccountSection` was written and could not run
  here: Playwright's browser needs `libglib-2.0.so.0`, which this machine does
  not have. The frames above are the check of that section instead.

## Not done, on purpose

- No real display name, email or avatar: the app has no account record, and the
  GenLabs profile API is not reachable from it. This needs the bridge described
  above, and a signed-in session that returns a profile.
- The signed-in rendering is therefore not shown. The section has no signed-in
  branch to fake.
- The frames are the web UI, not the Electron window.
- The new strings are English in every locale file, as stages 3 and 4 did.
- The Paseo account/help strings outside Settings (relay docs accessibility
  labels and the "Paseo CLI" install rows) are unchanged; they are not account
  text.
