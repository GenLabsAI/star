# Teams live test for issue #105

This folder holds a live run of the Star page against the live backend.
No fake server, no hand edits to app data.

- Page: https://genlabs.dev/star
- Backend: https://api.genlabs.dev/deca/v1
- Browser: real Chromium (Playwright), 1280x800
- Video: [teams-105-live.mp4](teams-105-live.mp4), 1 min 22 s

## Accounts

`help@genlabs.dev` was not used. I had no password or valid session for it.
The saved `TEST_SESSION_ID` answered 401, and the live `DECA_API_KEY` belongs
to `opencode@genlabs-managed-account.com`. The owner chose to go ahead with
two verified test accounts instead.

- Owner: `edriciud@guerrillamailblock.com`
- Member: `eauifhdr@guerrillamailblock.com`

Both accounts were created through the live sign-up page and verified
through a real email link delivered to a working inbox. Both signed in
through the normal GenLabs login form. No password, cookie, API key or
invite token appears in the video or in this folder.

## What the live run showed

The recording is the real run. Waiting stretches are played faster so the
video fits in 82 seconds. On-screen captions name each step and show the
real reply from the live backend.

| Step | Result |
| --- | --- |
| Owner signs in on genlabs.dev/star | Passed |
| Owner creates a team in the Teams dialog | Passed, POST /teams 201 |
| Owner clicks "Make an invite link" in the Teams dialog | **Failed, HTTP 400** `{"error":"email must be a valid email address"}` |
| Invite by email for the member, same signed-in session | Passed, POST /teams/<id>/invites 201 |
| Link a project to the team and create a thread in it | Passed, 201 and 201 (live API, see gaps) |
| Member signs in and accepts the invite in the Teams dialog | Passed, HTTP 200, "You joined Star Teams Live Demo 105 as a member." |
| Member list | Passed, GET /teams/<id>/members 200, owner and member visible to the member (live API, see gaps) |
| Member sees the team thread and opens it | Passed, team name and member role show in the top bar and the thread list |
| Member sends a prompt in the page | Passed, POST /runs 201, POST /prompt 202 (queued) |
| Owner sends a prompt while the run is active | Passed, POST /prompt 202 (queued behind the member prompt) |
| Queue order and sender | Passed in the backend. Both prompts in order, each with `actor.user_id` set to the sender. |
| Second run while a run is active | Refused as designed, HTTP 409 `{"code":"run_active","error":"another run is active in this thread", ...}` |
| Queued prompt gets answered | **Failed.** The run stayed `state=starting`, `run_state=created`. No runner picked it up, so no answer arrived. |

## Extra live API checks (same test accounts)

- Invite made for a different email, accepted by the member: HTTP 403
  `{"error":"invite is for a different email"}`.
- Plain member makes an invite: HTTP 403 `{"error":"Forbidden"}`.
- Plain member adds a member: HTTP 403 `{"error":"Forbidden"}`.
- No sign-in on team threads: HTTP 401 `{"error":"Unauthorized"}`.

## Gaps and failures found on the live page

1. **Make an invite link cannot work.** The Teams dialog sends
   `{"role":"member"}` with no email, and the live backend answers HTTP 400
   `email must be a valid email address`. The page has no email field for
   an invite. Invite by email only works through the API right now.
2. **No project link or share control.** The page has no way to link a
   project to a team or share a thread. I used the same live API from the
   signed-in page. After that the member did see the thread with the team
   name and role badge.
3. **No member list.** The page does not show team members. The API returns
   the full list to every member.
4. **Queued prompts are not shown in the page.** The backend records order
   and the sender of each queued prompt, but the page does not render the
   queued prompts or their sender. The page has no prompt action rows in
   the transcript.
5. **The cloud run did not start.** The run stayed `created` for more than
   7 minutes on the first probe and for the whole recorded run. Prompts
   stayed queued with reason `runner_not_ready`. So "attributed and
   answered" only got as far as "attributed and queued".

## Cleanup

The live API has no delete routes for test data: `DELETE /teams/<id>` is
404 and `DELETE /threads/<id>` is 405. I cancelled the active runs in the
test threads, which dropped the queued prompts. Left behind on the live
backend under test accounts only:

- `opencode@genlabs-managed-account.com`: teams `zz-live-test-105-probe`,
  `Star Live Test 105`; thread `ec852140-9120-4abe-a59f-e978c52a21c4`;
  two open invites (to example.com probe addresses).
- `jejtaaim@guerrillamailblock.com` / `yiddposu@guerrillamailblock.com`:
  earlier test teams `Star Live Test 105`, `Live Teams Test 105`; test
  threads from earlier probe attempts; open invites from the probe.
- `edriciud@guerrillamailblock.com` / `eauifhdr@guerrillamailblock.com`:
  test teams `Star Teams Live Demo 105` (four from the recorded tries,
  one per try); test threads; open invites from each try.

These can only be removed from the backend database by the owner.

## Files

- `teams-105-live.mp4` - the short screen video
- `run_live_flow.py` - Playwright driver (reads test account files from /tmp, no secrets in repo)
- `run.log` - step log with times and status codes
- `state.json` - captured statuses, queue attribution and run state
