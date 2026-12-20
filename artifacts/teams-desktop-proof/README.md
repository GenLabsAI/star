> **Update (2026-12-20):** `patches/0021-star-teams.patch` was updated for
> the owner's rules that are now live on GenlabsAPI: invites are by email and
> bind the join to that verified email, the Teams screen shows the full member
> list and a plain join refusal, and threads show `[team-public]` / `[private]`
> markers. Desktop source edits and unit tests were updated, but these Electron
> screenshots are from the earlier run and were **not** rerun against the new
> rules. The real-backend TUI proof is in `artifacts/teams-proof/real/`.

# Teams desktop proof (issue #105)

This folder holds a real run of Star Desktop built from
`feat/teams-star-desktop-105` (base commit `1b99893b4`). The backend was a
local fake, not the live GenLabs API. `fake_api.mjs` copies the team routes
and thread routes from the issue #105 backend comments.

The fake picks the account by the `sessionid` cookie:

- `sid-owner`: owner of Acme, can make invite links
- `sid-member`: member of Acme, can prompt
- `sid-viewer`: viewer of Acme, can only read
- `sid-joiner`: not in a team until it accepts an invite link

## What was run

- Cloned `getpaseo/paseo` at `6d9c2f71` (v0.20.2) and applied
  `patches/0001` through `patches/0021`.
- Ran `npm ci` in the Paseo tree.
- Ran `npm run build:app-deps`, `npm run build:server`,
  `PASEO_WEB_PLATFORM=electron npx expo export --platform web` in
  `packages/app`, and `npm run build:main --workspace=@getpaseo/desktop`.
- Served the built `packages/app/dist` files at
  `http://127.0.0.1:8081`.
- Ran the real Star Desktop entry in Electron
  (`electron packages/desktop --no-sandbox`) in Xvfb at 1600x1000 with
  `--in-process-gpu --disable-dev-shm-usage --remote-debugging-port=9222`.
  Playwright connected to the window debug port to click the real screens
  and save the screenshots.
- The Electron process talked to the local fake at `http://127.0.0.1:4777`
  through `DECA_AGENT_API_BASE_URL` and `DECA_SESSION_ID`.
- A local background service (`stard daemon run`) was running at
  `127.0.0.1:6767` so the app shell and History loaded.

The electron-builder installer was not built.

## Screens

| File | What it shows |
| --- | --- |
| `png/01-teams-list.png` | Teams screen for the owner. Acme is listed with the owner role. |
| `png/02-team-detail.png` | Acme detail with its projects and team threads. |
| `png/03-invite-link.png` | Invite link made for Acme, shown once with a Copy button. |
| `png/04-invite-copied.png` | Copy button reads Copied. The clipboard holds the same link. |
| `png/05-team-thread-member.png` | Shared fix opened as a member, with the team name and member role. |
| `png/06-team-thread-member-sent.png` | The member sends a prompt and the reply appears in the thread. |
| `png/07-team-thread-viewer-readonly.png` | Viewer opens the same thread, sees the read-only note, and the message box and Send are off. |
| `png/08-join-empty.png` | A new account opens Teams before accepting an invite. |
| `png/09-join-accepted.png` | The new account accepts the invite and joins Acme as a member. |
| `png/10-history-team-sessions.png` | History lists the team sessions with an Acme mark on each row. |
| `png/11-history-opened-team-thread.png` | Clicking a team row in History opens the team thread with the member role. |

## Fixed from this run

- The server build failed on patch `0020` because the forwarded session
  wrapper did not pass `forkSession` through. Added the forward in patch
  `0020`.
- Every user prompt in a team thread showed `You`, even prompts from other
  members. User prompts now read `Member`, and replies read `Assistant`.
- The team detail view kept the Make a team and Join a team cards below the
  team. They now show only on the Teams list.
- The viewer read-only screen repeated the same sentence three times. The
  note now shows once, and the disabled box says `Read only`.
- History showed the team name twice on each team row, as a badge and in the
  host column. The row now shows the team name once as the badge.
- Clicking a team session in History was checked and opens the team thread
  with the team name and role.

## Checks

- `npm run typecheck --workspace=@getpaseo/app`: passed.
- `npm run typecheck --workspace=@getpaseo/desktop`: passed.
- `vitest run src/teams/star-teams.test.ts`: 7 passed.
- `vitest run src/features/star-teams.test.ts`: 4 passed.
- `npm run build:server`: passed after the patch `0020` fix.

## Not checked

- The live GenLabs API, the unmerged teams backend, and two real accounts.
- Email invites. No email is sent.
- Live multiplayer, seats and pricing.
- The packaged installer and the auto-update feed.
