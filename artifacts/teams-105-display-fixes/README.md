# Teams display fixes (issue #105)

Proof for the two display bugs on branch `fix/teams-105-display-fixes`:

1. Star Desktop showed `[team-public]` on threads that do not belong to a team.
2. The terminal `/teams` list cut a member role to `ow…` on narrow terminals or
   with long email addresses.

## Files

| File | What it shows |
| --- | --- |
| `teams-dialog-full-roles.txt` | Terminal capture of the real `/teams` dialog (the Go `Teams.Draw` with the real styles) at 80 and 44 columns. Roles show in full: `owner`, `member`, `viewer`. At 44 columns the long email is shortened, not the role. |
| `desktop-team-tag-probe.txt` | Terminal capture from the patched Star Desktop helper `packages/app/src/teams/star-teams.ts` in the pinned Paseo tree with `patches/0001`–`0024` applied. A non-team thread shows no tag; a team thread shows `[team-public]` or `[private]`. |
| `scripts/desktop_team_tag_probe.mjs` | The script that produced `desktop-team-tag-probe.txt`. It expects the patched Paseo tree at `/tmp/paseo-check`; edit the import paths to run it elsewhere. |

## Notes

- The desktop capture runs the patched helper functions, not an Electron window.
  The Electron app was not rebuilt or opened for this fix.
- `patches/0001`–`0024` were replayed with `git apply` onto Paseo
  `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`; every patch applied cleanly.
- Go checks: `go build ./...` and `go test ./...` passed.
