# TUI command list proof

Real `star-core` binary driven in tmux at 140x70, with a local provider
that is never called. `before` was built from `main` (`2a5a87ada`);
`after` was built from branch `fix/tui-commands-launch` with the hidden
flag on the five non-beta entries.

## Files

- `before-command-list.txt` / `after-command-list.txt` — the command
  palette at the top of the list.
- `before-filter-<name>.txt` / `after-filter-<name>.txt` — the palette
  filtered for each cut command: `push-cloud-work`, `cloud-work`,
  `teams`, `open-team-thread`, `accept-team-invite`, plus `terminals`
  as the control that must stay visible.
- `before-help.txt` / `after-help.txt` — the full help screen, opened
  with `ctrl+g` (the key help list).

## Result

Before, all five cut commands show in the palette and in their filtered
views. After, each filtered view says `No matches.`, while `Terminals`
and the other commands still show. The help screen has the same key
hints before and after.

The normal sessions list (the `Sessions` dialog, `ctrl+s`) is fed by
`Workspace.ListSessions`, which on this branch reads local sessions
only. It does not merge account cloud or team threads. Team and cloud
threads are still reached by the slash commands `/teams` and
`/cloud work`, by Watchtower, and from the sessions list once a thread
has been opened and bound to a local session.
