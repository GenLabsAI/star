# Star Web teams from the GenLabs account API

## Cause

Star Web runs the Paseo app with the `genlabs` host in
`packages/app/src/hosts/genlabs/daemon-transport.ts`. There is no local
daemon. The Teams screen, the team thread screen and the session list call
`runStarTeamsRequest` on that host client. That call sends the daemon
protocol message `star_threads.request`. The GenLabs transport ignored that
message type, so the request never got a response, and the Teams screen
showed an empty "Your teams" list and never asked `api.genlabs.dev` for
`/deca/v1/teams` at all.

In one sentence: **Star Web's GenLabs host spoke the thread API but did not
answer the `star_threads.request` protocol message the team screens send, so
team reads and prompts never reached `api.genlabs.dev`.**

Baseline on the live hosted app at `https://deca.genlabs.dev/star/teams`
with the real owner account (`teamgrid1228-owner@maildrop.cc`): the page
made only `GET /deca/v1/threads?limit=100` (200) and showed "Your teams"
with no teams. See `00-baseline-hosted-owner.txt` and
`00-baseline-hosted-owner.png`. Reproduce with
`node artifacts/star-web-teams/repro_baseline.mjs owner`.

## Change

Patch `0036-star-web-teams.patch` (on top of patches `0001`-`0035`):

- `packages/app/src/hosts/genlabs/star-teams.ts` (new): handles the browser
  `star_threads.request` actions (`teams`, `teamProjects`, `teamThreads`,
  `threads`, `sharedThreads`, `thread`, `markSeen`, `prompt`, `answer`)
  against the same `/deca/v1` routes and with the same rules and response
  shape as the daemon's `packages/server/src/server/star-threads/star-teams.ts`.
- `packages/app/src/hosts/genlabs/daemon-transport.ts`: handles
  `star_threads.request` and replies with `star_threads.response`
  (`{ requestId, result }`).
- `packages/app/src/hosts/genlabs/api.ts`: exports `requestJson` and accepts
  extra headers (used only for the per-device `X-Star-Device-Id` seen call).
  The shared 401 handler still runs, so an expired session still shows the
  sign-in gate.
- `packages/app/src/hosts/genlabs/star-teams.test.ts` (new): 4 tests for the
  section list, thread read/private refusal, prompt/answer path and seen
  call.

No backend change is needed. The live server already serves the team
routes and enforces visibility: the member account's team list contains only
the public threads, and `GET /deca/v1/threads/<private owner id>` returns
404. The browser calls those same routes with the signed-in session cookie.
Team management is not added to Star Web, Desktop or the TUI.

## Proof (live API, real accounts)

`artifacts/star-web-teams/proof.mjs` serves the built `dist-star-web` on
`http://127.0.0.1:3002` and proxies `/deca/v1` to `https://api.genlabs.dev`
with the browser's session cookie, so the live server rules apply without
cross-origin CORS from the local port. Accounts used:
`teamgrid1228-owner@maildrop.cc` and `teamgrid1228-member@maildrop.cc`, team
"TeamGrid 1228". No prompts or answers were sent.

Observed (raw text in `proof-results.json`, requests in `proof-api-log.txt`):

- Signed out: the sign-in gate stays (`01-signed-out-gate.png`).
- Owner Teams page: `GET /deca/v1/teams` 200; "Your threads", "Shared with
  you", "Team threads" lists, "Your teams" with "TeamGrid 1228 · Your role:
  owner" (`02-owner-teams.png`).
- Owner team detail: project `github.com/genlabsai/teamgrid-1228`,
  `[team-public]` and `[private]` team threads (`03-owner-team-detail.png`).
- Owner opens the team thread "Grid public cloud": title, "TeamGrid 1228",
  `[team-public]`, role owner, transcript and prompt composer
  (`04-owner-team-thread.png`).
- Member Teams page: team "TeamGrid 1228 · Your role: member", public team
  threads listed, `Grid private cloud` not present (`memberSeesPrivate:
  false`, `05-member-teams.png`).
- Member opens "Grid public cloud": team name, `[team-public]`, role member,
  transcript and prompt composer (`06-member-team-thread.png`).
- Member opens the owner's private thread by id: `GET /threads/<id>` returns
  404 and the screen shows "This thread is not shared with your account. It
  may be private." (`07-member-private-refused.png`).
- The automatic `POST /threads/<id>/seen` returned 404 (the seen route is not
  deployed); no data was created by it.

## Checks run

- `npx vitest run src/hosts/genlabs src/teams/star-teams.test.ts src/teams/thread-seen.test.ts`
  in `packages/app` on the patched tree: 6 files, 49 tests passed (includes
  the new 4 tests).
- `npm run build:star-web` in the patched tree: exit 0, 81 files, 28 MB.
- Go 1.27.5 (portable toolchain in `/tmp`): `go build ./...` exit 0;
  `go test ./internal/threads -count=1` passed. No Go files were changed.

## Patch tree

Built from pinned `getpaseo/paseo` `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`
with `patches/0001`-`0036` applied in order. The build folder is excluded
from the Star worktree.
