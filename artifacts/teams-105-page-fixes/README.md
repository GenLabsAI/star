# Teams page fixes for issue #105

This folder holds the proof for the page fixes on issue #105.
The page source is not in `GenLabsAI/star`. It lives in `GenLabsAI/GenLabs`
(the site repository). The code changes are on a branch there and are not
merged to main and not deployed.

- Site repo branch: `fix/teams-105-page-gaps`
- Site repo commit: `e17fbeba8c03a067eea897f377083bd185c2f4a1`
- Files changed: `star.html`, `js/star.js`, `styles/star.css`

## What changed in the page

1. **Invite by email only.** Each team card has an email field and a
   `Make invite link` button. The page checks the address, sends it in the
   request body (`{email, role: "member"}`), and shows the result in plain
   words: "This invite is for <email>. Only a signed in account with this
   verified email can join as a member." Empty and badly formed addresses
   are refused before any call. Server errors such as
   `email must be a valid email address` also show a plain message.
2. **Members, projects, threads on the team card.**
   - Members: full list from `GET /teams/<id>/members`, with each role.
   - Projects: owners and admins get a field and a `Link project` button.
     It calls `POST /teams/<id>/projects`. A plain member sees the list
     and the note "Only team owners and admins can link a project."
     A project owned by another team (HTTP 409) shows
     "This project is already linked to a team."
   - Threads: the team card lists team threads with a `Public` or
     `Private` tag and a line on who can see it. Each row opens the
     thread. The thread owner gets `Share with team` or `Make private`,
     which calls `PATCH /threads/<id>` with `{"visibility": "public"}` or
     `{"visibility": "private"}`.
3. **Waiting prompts with the sender.** The thread shows a
   `Waiting to send` box when the server reports queued prompts. Each
   prompt shows the sender and its place in line. Your own prompt reads
   `You (<email>)`. Another member's prompt shows their email. The text
   and order come from `GET /threads/<id>/state` (`queued_prompts`).
4. **Private or public when a thread is made.** When the repository typed
   on the new thread screen is a linked team project, the page asks
   "Who can see this thread?":
   - `Only me` (private): "Private. No one else on the team can open it."
   - `Everyone on <team>` (public): "Public. Every team member can open
     it, prompt and answer."

   Private is the default. The page sends `visibility: "private"` or
   `visibility: "public"` in `POST /threads` (the live server accepts
   only these two words; `team-public` gets HTTP 400). The open thread
   shows `Private to me` or `Public to team` in the team bar, and the
   sidebar marks team threads `Private` or `Public`.

## How it was tested

- Live server: `https://api.genlabs.dev/deca/v1`. No fake server.
- Real Chromium (Playwright) at 1280x900.
- Two verified test accounts from the earlier run:
  `edriciud@guerrillamailblock.com` (owner) and
  `eauifhdr@guerrillamailblock.com` (member).
- The changed page files from the branch were served at the real URL
  `https://genlabs.dev/star` with request interception. Every API call
  went to the live server with the signed-in session cookie.

Two limits of the sandbox, stated plainly:

- The sandbox browser crashed on the `genlabs.dev` home page, so I could
  not sign in through the form again. The test used the live session
  cookies saved from the earlier real form sign-in (the same two accounts).
- The sandbox has no system fonts. Local font files were served with the
  page so text could draw. This does not change the page code.

So this run proves the changed page code against the live server. The
deployed page still serves main until the owner merges and releases.

## Results from the run (page-test-results.json)

| Check | Result |
| --- | --- |
| Team card shows both members with roles | Passed |
| Invite with empty email | Page error: "Enter the email address for the invite." No request |
| Invite with `not-an-email` | Page error: "Enter a valid email address for the invite." No request |
| Invite by email from the page | Passed. Request carried `email` and `role: "member"`. HTTP 201. Label named the email. |
| Link a project owned by another team | HTTP 409, page error "This project is already linked to a team." |
| Link a new project from the page | Passed. HTTP 201. Chip appeared. |
| Repo matches a team project | Visibility choice shown, with the team name |
| Create a private thread | Passed. Sent `visibility: "private"`, HTTP 201, server stored `private`. Bar showed "Private to me" and "Share with team". |
| Waiting prompts, one sender | Passed. Box showed "You (owner email)" and the text. |
| Share with team | Passed. `PATCH {"visibility":"public"}` HTTP 200. Bar showed "Public to team". |
| Member sees the shared thread | Passed. Member opened it and saw the owner's waiting prompt with the owner email. |
| Member sends a prompt while the run is active | HTTP 202, queued. |
| Owner sends a second prompt while the run is active | HTTP 202, queued. |
| Three waiting prompts, two senders | Passed. Owner view: You, member email, You. Member view: owner email, You, owner email. Line order 1, 2, 3 matched the server. |
| Make private | Passed. `PATCH {"visibility":"private"}` HTTP 200. |
| Member after the thread is private | Thread gone from the member's sidebar and team card. Direct read: HTTP 404. |
| Member team card | Sees members and projects. No link control, no invite control. Plain notes shown instead. |

## Pictures

All pictures are real screenshots from the run above. The invite link
value in `02` is blocked out on purpose. No password, cookie, key or
invite token is shown in any file here.

- `01-teams-dialog-owner.png` - owner team card: members, projects,
  link field, threads with Public/Private tags and share controls
- `02-invite-for-email.png` - invite by email with the plain label; link
  value hidden
- `03-project-linked.png` - new project chip after linking
- `04-visibility-choice.png` - "Who can see this thread?" choice
- `05-private-thread-queued-owner.png` - private thread, "Private to me",
  "Share with team", one waiting prompt with sender
- `06-private-thread-shared.png` - after Share with team (the button
  reads "Saving..." for a moment while the page reloads team data)
- `07-teams-dialog-member.png` - member view of the team card
- `08-queued-prompts-two-senders-owner.png` - three waiting prompts as
  the owner sees them
- `09-queued-prompts-two-senders-member.png` - the same three as the
  member sees them
- `10-member-dialog-private-hidden.png` - member team card after the
  owner made the thread private

## Still open

- The page fix is not deployed. It needs a review, a merge to main and a
  release in `GenLabsAI/GenLabs`.
- Invites are by verified email, but no email is sent. The page gives a
  link for that address and says so. Decide if that is enough.
- The cloud runner still did not start runs for the new test accounts.
  Waiting prompts stay queued and get no answer. Not touched here, as
  asked.
- The default for a new team thread is now private. Say if you want
  public as the default instead.

## Test data left on the live server

The live server has no delete routes for teams, threads or invites, so I
did not clean these up. Active runs were stopped with `POST /cancel`,
which dropped their waiting prompts. Left behind on the test accounts only:

- Team `Star Teams Live Demo 105` (`073ff64e-...`) has extra linked
  projects `github.com/genlabsai/star-page105`,
  `.../star-page105b`, `.../star-page105c`, and the probe key
  `github.com/genlabsai/star-742b8d58` belongs to another test team.
- Invites in that team made for `page105check@`, `page105check2@`,
  `page105check3@`, `page105check4@guerrillamailblock.com`.
- Threads titled `Page test 105: ...`, `Debug page send: ...` and
  `zz probe ...` in the team project. Their runs are stopped.

## Files

- `run_page_test.py` - Playwright driver. Needs `/tmp/acct1v.json` and
  `/tmp/acct2v.json` (not in the repo) and a local checkout of
  `GenLabsAI/GenLabs` at the branch in `GENLABS_SRC`.
- `page-test.log`, `page-test-results.json` - run log and results
- `01` to `10` PNG files - screenshots listed above
