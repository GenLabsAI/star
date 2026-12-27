# TUI mode proof captures

All captures were made from `bin/star-core` built from this worktree, driven in
tmux. No provider credentials are available on this machine, so the model is
the scripted local OpenAI-compatible endpoint in `stub_model.py`. The Star
binary, agent loop, tools, permission modes, autopilot and TUI are production
code. `record.sh` reruns every scenario in a fresh workspace and HOME.

## Plan mode (`/plan` command palette)

- `plan-after-palette.txt`: `/plan` closed the palette and switched the status
  bar to `PLAN MODE` with the plan agent prompt (`P Let's plan`).
- `plan-write-attempt.txt`: prompt `CREATE_FILE plan proof`; the plan agent
  had only read-only tools, refused `write` with `tool not found: write`, and
  no file was created.
- `plan-requests.jsonl`: request tool list has no `write`, `edit`, `bash` or
  other write tool; system prompt is the plan agent.
- `plan-file-check.txt`: `mode-proof.txt was NOT created`.

## Sysadmin mode (same write prompt, plus dangerous command)

- `sysadmin-healthy.txt`: palette `/toggle_sysadmin` selected the existing
  sysadmin mode; badge `SYSADMIN MODE` and sysadmin prompt (`# Sysadmin mode!`).
- `sysadmin-write-created.txt`: same `CREATE_FILE` prompt wrote the file with
  the write tool.
- `sysadmin-write-requests.jsonl`: tools include `write` and `bash`.
- `sysadmin-file-check.txt`: file content is `hello from agent`.
- `plain-danger.txt`: plain mode blocked `curl --version`:
  `blocked: curl is a dangerous command...`.
- `sysadmin-danger.txt`: sysadmin mode ran `curl --version` and returned curl
  8.5.0 output. Sysadmin still bypasses the block list as before.
- `plain-danger-requests.jsonl`, `sysadmin-danger-requests.jsonl`: request
  tool lists for both runs.

## Yeehaw mode (`/yeehaw` and mode menu)

- `yeehaw-armed.txt`: fresh landing screen with no session; `/yeehaw` closed
  the palette, showed the `YEEHAW MODE` badge, and kept the editor usable for
  the first prompt.
- `yeehaw-autopilot.txt`: prompt `AUTOPILOT_TEST`; after the first answer the
  Yeehaw Autopilot meta request ran and queued an `Automated` prompt
  `Run the verification step now.`; the second primary turn answered
  `Second turn after autopilot: verification done.`. Editor shows the
  yeehaw working prompt (`Prrrrrrrr...`).
- `yeehaw-requests.jsonl`: `first-turn` (normal agent tools), then
  `autopilot-command` with the `Yeehaw Autopilot` system prompt, then
  `after-autopilot` on the primary agent, then
  `autopilot-terminate` returning `TERMINATE_YEEHAW_LOOP`.
- `yeehaw-menu-armed.txt` and `yeehaw-menu-autopilot.txt`: same arming and
  autopilot proof when Yeehaw is picked from the `Alt+M` mode menu.
- `yeehaw-menu-requests.jsonl`: same request sequence as the palette run.

No stderr output or crashes in `/tmp/star-tui-modes-proof/*/stderr.log`.
