# Teams real-backend proof (issue #105)

These screenshots come from the real `star` binary built from this branch's
source and driven in a pseudo terminal, against a local GenlabsAPI `main`
`9a4e74d` process with its own local Postgres. Production secrets were unset
and only local test accounts (`@local.test`) were used. Nothing was sent to
`api.genlabs.dev`.

The local backend also had a local HTTPS stub for the GitHub dispatch and a
local fake ACP runner for the cloud agent: a prompt starts a run, the runner
asks a question, the answer arrives back through the hub, and the run
finishes. No real cloud model or GitHub call was made.

## Rule proof in the screens

| Rule | Screens | What you see |
| --- | --- | --- |
| Invite one email; a different account is refused; the matching verified email joins | `owner-02`, `owner-03`, `join-01`, `join-02`, `join-03`, `join-04` | Owner enters `member@local.test` in the invite-by-email dialog. The link says only the signed-in account with that verified email can join. Signed in as `other@local.test`, accepting shows `ERROR This invite is for a different email address. Sign in with the email it was sent to.` Signed in as `member@local.test`, accepting shows `OKAY! Joined team Acme as member.` |
| Team-public thread: a second member reads it, sends a prompt, answers a question | `member-02`, `member-03`, `member-04`, `member-05`, `member-06` | Member sees `[team-public] Shared login fix`, opens it, reads the existing transcript, sends a prompt, sees the question form, picks `Yes, cover refresh too`, and then sees `Cloud: Answer sent to the cloud agent ...`, the assistant reply, and `Cloud: Cloud run finished.` |
| Private thread: a second member cannot open it; a directly added member can | `private-01`, `private-02`, `direct-01`, `direct-02`, `direct-03` | Member opens a private thread by id and gets `ERROR This thread is not shared with your account. It may be private.` The directly added viewer sees both `[team-public] Shared login fix` and `[private] Private notes`, and opens `Private notes` with `Acme · prompt · private` in the sidebar. |
| Every member sees the full team member list | `owner-01`, `join-05`, `member-01`, `direct-01` | Owner, new member, and directly added viewer each see Acme's full list: `owner@local.test · owner`, `direct@local.test · viewer`, `member@local.test · member`. |

## Server-side checks (same local run)

After the member prompt and answer, the hub state for the public thread was
`state: done`, `pending_question: null`, `last_question.answered: true`, with
the recorded answer `Yes, cover refresh too`. The local runner log showed the
prompt and the answer arriving as `optionId: yes`. The refusal and join were
also checked against the local team routes.

## Fixes made from this real run

- Star TUI: show a plain join refusal from the hub (`This invite is for a
  different email address...`, `Verify your email address...`, etc.) instead
  of a raw error.
- Star TUI: show a clear `[team-public]` / `[private]` marker on team threads
  and in the thread sidebar, and fill visibility from the hub snapshot.
- Star TUI: add the full team member list to the Teams dialog and `/teams`
  command; invite by email instead of a bare invite link.
- Star TUI: fix a real crash in the list component when opening an empty
  thread (empty list `SetItems` left a stale offset and `Images` could index
  out of range).
- Star TUI: open a fresh stream and resync the thread when a live stream
  ends, so a run started later while a thread is open updates the chat view.
- Star Desktop: patch `0021` now asks for an email on invite, shows the member
  list, shows `[team-public]` / `[private]` markers, and shows the hub's plain
  join refusal. The desktop Electron screenshots in
  `artifacts/teams-desktop-proof/` were not rerun against the new rules; see
  that folder's README.

## Re-run files

`frames/` holds the captured text frames, `grids/` the per-cell grids, and
`png/` the rendered screenshots. `scripts/` holds the local proof drivers
(`drive.py`, `seed.py`, `proxy.py`, `stub.py`, `runner.py`).
