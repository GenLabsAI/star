# Teams desktop proof (issue #105)

This folder holds a real run of Star Desktop against the local GenlabsAPI
`main` (`9a4e74d`) with its own local Postgres, production secrets unset, and
four local test accounts (`owner@local.test`, `member@local.test`,
`other@local.test`, `direct@local.test`). Nothing was sent to
`api.genlabs.dev` and no live account was used.

The Desktop app was built from `getpaseo/paseo` at `6d9c2f71` with
`patches/0001` through `patches/0021` applied, then launched in Electron
with Playwright connected to the window debug port to click the real
screens and save the screenshots.

## What was run

- Local GenlabsAPI `main` `9a4e74d` with local Postgres, local session rows
  for the four test accounts, and production API keys unset.
- Local GitHub-dispatch proxy, fake ACP runner and model stub only for the
  cloud-runner prompt and question step. The team and thread routes,
  permission checks and data were the real GenlabsAPI code and Postgres.
- `npm ci` once in the Paseo tree, then `build:app-deps`, `build:server`,
  `PASEO_WEB_PLATFORM=electron npx expo export --platform web`, and
  `build:main --workspace=@getpaseo/desktop`.
- Real Star Desktop Electron windows, one test account at a time, against
  `http://127.0.0.1:8000` through `DECA_AGENT_API_BASE_URL` and
  `DECA_SESSION_ID`.

The electron-builder installer was not built.

## Screens

| File | What it shows |
| --- | --- |
| `png/01-teams-list.png` | Owner Teams list: Acme with the owner role. The owner does not see their own private thread under Shared with you. |
| `png/02-team-detail.png` | Acme detail for the owner: members, projects, and both team threads marked `[team-public]` and `[private]`. |
| `png/03-invite-link.png` | Invite made for `member@local.test`, with the plain note that only that verified email can join and the link works once. |
| `png/04-other-refusal.png` | `other@local.test` tries the invite and is refused: "This invite is for a different email address. Sign in with the email it was sent to." |
| `png/05-join-accepted.png` | `member@local.test` accepts the same invite: "Joined team Acme as member." |
| `png/06-member-detail.png` | Acme detail for the member: the full member list (owner and member) is visible, and only `[team-public] Shared login fix` is listed. |
| `png/07-public-thread-open.png` | The member opens the team-public thread. The header shows `Acme`, `[team-public]`, and the member role, with a working prompt box. |
| `png/08-question.png` | The member sends a prompt; the run asks "Should the fix also cover the refresh route?" and the answer options are shown. |
| `png/09-answered.png` | The member picks "Yes, cover refresh too"; the run continues and answers in the thread. |
| `png/10-member-private-refusal.png` | The member tries to open the private thread by id and is refused with only: "This thread is not shared with your account. It may be private." No visibility marker or prompt box is shown. |
| `png/11-direct-shared-list.png` | `direct@local.test`, who was added directly to the private thread, sees it under Shared with you marked `[private] Private notes`. |
| `png/12-direct-private-open.png` | The directly added account opens the private thread: `Shared with you`, `[private]`, role `prompt`, the private message, and a working prompt box. |

## Fixed from this run

- A team member on a team-public thread was wrongly shown as read-only
  because the API sends permission keys like `can_prompt` and
  `can_answer`; those keys are now read correctly.
- Sending a prompt or an answer now calls the real
  `POST /deca/v1/threads/<id>/prompt` and `/answer` routes instead of
  appending a message event.
- The thread screen now loads the pending question, shows its text and
  option buttons, can answer with text or an option, and refreshes while
  open so the question and the reply appear without leaving the screen.
- The join notice showed "Joined team team as member."; it now looks up and
  shows the real team name ("Acme").
- A refused private thread showed the `[team-public]` marker, the role, and
  a prompt box; those are now hidden on refusal, leaving only the plain
  refusal sentence.
- The thread header showed the team UUID; it now shows the team name (or
  "Shared with you" for a directly shared thread).
- Directly shared threads now appear in Teams under Shared with you (and in
  History), and Teams has an "Open a team thread" box for opening a thread
  by id, matching the terminal app.
- The stale screenshots from the earlier fake-backend run were replaced.

## Checks

- `npm run typecheck --workspace=@getpaseo/app`: passed.
- `npm run typecheck --workspace=@getpaseo/desktop`: passed.
- `vitest run src/teams/star-teams.test.ts`: 9 passed.
- `vitest run src/features/star-teams.test.ts`: 7 passed.
- `npm run build:server`: passed.
- `patches/0001` through `patches/0021` apply cleanly to Paseo `6d9c2f71`.

## Not checked

- The live GenLabs API and production accounts.
- Email delivery (no email is sent by the invite flow).
- Live multiplayer, seats and pricing.
- The packaged installer and the auto-update feed.
