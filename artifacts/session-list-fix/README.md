# Session list fix: own threads, team filter, local read-only

Branch: `fix/session-list-own-threads`, based on `release/jan1-candidate` at
`ab39aa875`. Nothing was pushed to `release/jan1-candidate`, `main` or a tag.
Nothing was merged or deployed. `patches/0032-rpm-package-name.patch` and
`fix/desktop-rpm-package-name` were not touched.

## Cause

Star Desktop and the Go TUI merged the account session list in the wrong
shape.

1. The account list response already has three fixed sections: `yours`,
   `shared` and `team`. Desktop `useTeamSessions` skipped the `yours` section
   and added `shared` and `team` rows only. So History never received the
   signed-in account's own cloud threads. With no team rows and no local
   daemon sessions in a fresh profile, History was empty (`No sessions yet`).
2. History had no team filter, so team rows from the account list were shown
   by default.
3. The server put a `visibility` value on personal rows, and Desktop showed a
   `[team-public]` marker whenever a thread had a visibility or team field.
   The account API returns `visibility: public` on all 111 live personal
   threads, so every personal row and personal thread screen got the marker.
4. The Go account merge dropped own threads with `source == "local"`, added
   all team threads without a section, and the TUI dialog showed them all by
   default and had no team filter.

## Baseline reproduced in the real app

Pictures: `baseline/baseline-01-teams.png`, `baseline/baseline-02-personal-thread.png`,
`baseline/baseline-03-history.png`. Log: `baseline/baseline.txt`.
Proxy log: `logs/baseline-proxy.log` (bodies from that first run were gzip and
were not decoded; the summary below comes from the live API query and the
baseline app log).

Live account `help@genlabs.dev` on `api.genlabs.dev`:

- `GET /deca/v1/teams` returned `{"teams":[]}`.
- `GET /deca/v1/threads?limit=100` returned 111 threads, all `role: owner`,
  all `visibility: public`, 61 `source: cloud` and 50 `source: local`.
- Teams screen showed `Your threads` with 111 rows and all 111 had
  `[team-public]`.
- A personal cloud thread (`Pass 5 star clone freq 1`) showed `Your thread`,
  `[team-public]`, `Your role: owner`.
- History showed `No sessions yet` with 0 session rows.

## What changed

Go TUI and workspace merge:

- `internal/threads/api.go`: added a non-JSON `AccountSection` field on the
  thread model.
- `internal/threads/work.go`: `AccountThreads` now includes every own thread
  from the account list (cloud and local), fills in team metadata from team
  routes without duplicates, and sets the section the same way as the Desktop
  server: owner is `yours`, a team route row that the caller does not own is
  `team`, otherwise `shared`.
- `internal/workspace/app_workspace_sessionlist.go`: session entries carry
  `Section` and `ReadOnly`. An account local thread with no local session on
  this device is marked read-only and its location reads `local, read-only`.
- `internal/ui/dialog/sessions.go`: team threads are hidden by default. The
  `ctrl+t` key toggles them, the help line shows it, and when only hidden team
  threads exist the dialog says so.
- `internal/ui/model/sessionlist.go`: passes the team section flag to the
  dialog row.
- Tests updated in `internal/threads`, `internal/workspace`,
  `internal/ui/dialog` and `internal/ui/model`.

Star Desktop (patch `patches/0033-session-list-own-threads.patch`, applied on
top of patches 0001 through 0031):

- `packages/server/src/server/star-threads/star-teams.ts`: personal (`yours`)
  rows no longer get a `visibility` value. Team and shared rows keep their
  existing behavior.
- `packages/app/src/teams/use-team-sessions.ts`: builds rows for all sections,
  labels the section, sets a team name only for real team rows, and marks
  account local rows with the `local, read-only` badge.
- `packages/app/src/screens/sessions-screen.tsx`: History hides team rows by
  default. A single `Show team threads` / `Hide team threads` button appears
  only when team rows exist.
- `packages/app/src/components/agent-list.tsx`: shows the local read-only
  badge.
- `packages/app/src/screens/teams-screen.tsx`: the visibility marker is shown
  only for team-section rows.
- `packages/app/src/screens/team-thread-screen.tsx`: the visibility marker is
  shown only for real team threads, not personal threads.
- Paseo tests updated in `star-teams.test.ts` (server and app).

## Proof

The Linux unpacked Star Desktop app was rebuilt from the patched tree with
these changes. It ran on the virtual display against the live API through the
recording proxy, with a fresh profile. Live proof log:
`proof/live/proof.txt`. Proxy log: `logs/live-proxy-fixed.log`.

Live API request seen by the proxy:

- `GET /deca/v1/teams` returned 0 teams.
- `GET /deca/v1/threads?limit=100` returned 111 threads: 111 owner, 50 local,
  61 cloud, 111 public.

| Check | Baseline | After fix |
| --- | --- | --- |
| Teams `Your threads` rows | 111 | 111 |
| `[team-public]` markers on personal teams rows | 111 | 0 |
| Personal cloud thread marker | 1 | 0 |
| Personal cloud thread owner line | `Your role: owner` | `Your role: owner` |
| History empty state | shown | not shown |
| History session rows | 0 | 111 unique rows |
| History rows with `local, read-only` badge | 0 | 50 |
| Open local row from another device | not reachable | shows the another-device read-only message and a `Read only` composer with send disabled |

Screenshots:

- `proof/live/live-01-teams.png`: Teams `Your threads`, 111 own rows, no
  `[team-public]` markers.
- `proof/live/live-02-personal-thread.png`: personal cloud thread, `Your
  thread`, `Your role: owner`, no marker.
- `proof/live/live-03-history.png`: History with the account's own sessions,
  including 50 `local, read-only` rows.
- `proof/live/live-04-local-readonly.png`: a local run from another device
  opened from History, with the read-only message and disabled send.

Team filter proof used the local stand-in account API (`scripts/fake_account.mjs`)
because the live account has no teams. Stub proof log:
`proof/stub/proof-stub.txt`.

- Teams showed 2 `yours` rows, 1 `shared` row and 1 `team` row. Personal rows
  had no marker; the team row kept its `[team-public]` marker.
- History showed the own cloud thread, the local read-only row and the shared
  row, but hid `Team login fix` by default.
- History showed the `Show team threads` button. After the click the team row
  `Team login fix` with the `Acme` badge appeared and the button read
  `Hide team threads`.
- Opening the stub local run from History showed the another-device read-only
  message.

Stub screenshots:

- `proof/stub/stub-01-teams.png`
- `proof/stub/stub-02-history-team-hidden.png`
- `proof/stub/stub-03-history-team-shown.png`
- `proof/stub/stub-04-local-readonly.png`

Checks run:

- Go: `go build ./...` passed. `go test ./internal/threads ./internal/workspace
  ./internal/ui/dialog ./internal/ui/model` passed (the workspace test was run
  with live account environment variables unset so it used its local fake).
- Paseo: app and server typecheck (`tsgo --noEmit`) passed. `star-teams.test.ts`
  passed in the server workspace (7 tests) and in the app workspace (11
  tests).
- Patch `patches/0033-session-list-own-threads.patch` reverse apply check
  passed against the patched tree.

## What needs the owner

- The live account has no teams, so the hidden-by-default team filter and the
  team row marker were proven with stub data. A check on a real account with a
  team is still needed.
- The Go TUI changes are covered by package tests, not by a terminal screenshot
  in this pass.
- The packaged proof is the Linux unpacked app. Windows and macOS installers
  were not built here.
- The origin device of an account-listed local run still relies on the local
  session row for control. Another device is read-only as required. If the
  origin device also needs an explicit device check for the account row, that
  is a separate follow-up.
- `patches/0033-session-list-own-threads.patch` must be included with the next
  candidate update; this branch only carries the new patch file and Go source
  changes.
