# Teams terminal proof (issue #105)

This folder holds a real terminal run of the `star` binary built from
`feat/teams-star-105`. The backend in this proof is a small local fake
(`fake_api.py`). It is not the live GenLabs API. The fake copies the team
routes listed in the issue #105 backend comments.

`drive.py` starts Star in a pseudo terminal at 140x45 with true colour and
looks it at `http://127.0.0.1:8961` through `DECA_AGENT_API_BASE_URL`.

## What the frames show

- `owner` flow: `/teams` lists Acme as owner, opens the project, opens
  `Shared fix` in the normal chat view with `Acme · owner` in the sidebar,
  then makes an invite link with `i` in the Teams dialog. Escape closes the
  invite dialog back to the Teams dialog.
- `member` flow: says that the member opens the same shared thread, sees
  `Acme · member`, sends a prompt, and gets a reply. The fake records the
  prompt events on the shared thread.
- `viewer` flow: opens the same shared thread (it now holds the member's
  prompt and reply), sees `Acme · viewer`, sends a prompt, and gets one
  plain line: `You can only read this team thread.`
- `join` flow: opens the command palette, picks `Accept Team Invite`, pastes
  the invite link, joins Acme as member, and sees Acme in `/teams`.
- `watch` flow: `/cloud work` shows the account's own row and the team
  sessions marked with their team name. Opening `[Acme] Shared fix` lands
  in the normal chat view with `Acme · member` and the shared transcript.

## Fixes made from this run

- Show the team name and role in the sidebar for a team thread.
- Pass the team name when opening a team session from Watchtower, so it
  keeps its role and access.
- Select the first usable row when the Teams dialog opens.
- Add `i` in the Teams dialog to make an invite link.
- Add `Accept Team Invite` to the command palette. Typed `/teams invite`
  and `/teams accept` were swallowed by the command palette before.
- Wrap the invite note and link inside the dialog instead of cutting them.

## Re-run

```sh
/tmp/teams-venv/bin/python artifacts/teams-proof/fake_api.py 8961 /tmp/teams-fake-api.log &
/tmp/teams-venv/bin/python artifacts/teams-proof/drive.py /tmp/star-teams-bin/star-core artifacts/teams-proof/out all
/tmp/teams-venv/bin/python artifacts/render_tui.py --pattern 'tui-teams-*.json' \
  --out-dir artifacts/teams-proof/png artifacts/teams-proof/grids
```
