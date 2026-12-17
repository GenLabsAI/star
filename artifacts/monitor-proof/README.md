# Monitor proof: Star watches a command in the thread and comes back on its own

Issue #45: Star told the agent it could watch a server and then did not bring
the agent back when the server ended. The watch tool is now wired all the way
through:

- The monitor call keeps its own line in the transcript. It reads
  "Star is monitoring a command" while the command runs, then
  "Star watched a command" with the exit status and output. It is not a
  dialog, not a message in the user's voice and never an XML tag.
- The exit reaches the agent as a background job report, the same path a
  finished `bash` background job takes. A session that is busy folds the
  report into the running turn, so a question asked at the wrong moment
  cannot lose the wakeup.
- A run that cannot report the exit says so in the tool result at the time,
  instead of promising a wakeup it cannot make.

`frames/` holds stills cut from colour recordings of the real Star binary
driving the real agent loop, the real tool list, the real `monitor` tool, the
real background shell, the real job report, the real wakeup and the real
Bubble Tea TUI. The model is a scripted local OpenAI-compatible endpoint
(`stub_model.py`): this machine has no provider credentials, so a real model
could not be driven from here. Everything above the model is production code
built from this worktree; nothing in Star is mocked.

## The frames

| Frame | Caption |
| --- | --- |
| `01-monitoring-line` | The agent asks to watch the dev server. The transcript shows `● Star is monitoring a command`, the command and `Running`. No dialog is open. |
| `02-question-while-monitoring` | While the line still says `Running`, the question "Which port is it on?" was typed into the composer and answered. The monitor kept running. |
| `03-exit-wake` | The server was killed from outside Star. The line is now `Star watched a command · Finished after 3s · Exit code 143` with the output tail. A second later the agent reports what happened, with no user message between. |
| `04-clean-transcript` | The whole exchange in one transcript: question, answer, exit line, job report and the agent's own report. No `<monitor` tag, no dialog. |

## The recordings

`cast.py` runs `bin/star` in a 170x45 pty (1700x1000 pixels) with
`TERM=xterm-256color`, `COLORTERM=truecolor` and `CLICOLOR_FORCE=1`, and
records every byte the TUI writes to an asciinema v2 cast. There is no tmux in
the path and no plain-text capture, so the SGR colour Star emits survives.

`render_cast.py` refuses a cast that carries no SGR colour, replays it through
a terminal emulator, paints the named screen with JetBrains Mono on the 170x45
grid, then scales the bitmap to exactly 1700x1000.

`record.sh line|question|exit|full` records one stage each. In the exit stage
the kill is a `pkill` on the fixture process from outside the agent, so the
exit line and the wakeup can only come from the monitor.

`stub-requests-*.jsonl` is the stub's audit log of every request. The monitor
tool is in the request's `tools` array, and the request after the kill carries
the `<job-report>` as the last user-role message. Nothing on screen shows that
prompt.

## What it does not prove

- **Model judgement.** The stub decides what to call and what to say. It does
  not show that a real model chooses `monitor` for "tell me if it crashes" or
  answers the mid-run question well.
- **Permissions.** The fixture allows the tools it needs. `monitor` starts a
  background shell without a permission prompt; that predates this change.
- **Several monitors at once.** Each monitor keeps its own line, but the proof
  runs one at a time.
- **A released binary.** This work is on a branch, not merged and not
  released, so the binary in the frames is built from this branch.

## Re-running it

```sh
python3 -m venv .prooftools && .prooftools/bin/pip install pillow pyte
# Put JetBrainsMono-Regular.ttf and JetBrainsMono-Bold.ttf in .prooftools/fonts.
bash artifacts/monitor-proof/record.sh line
bash artifacts/monitor-proof/record.sh question
bash artifacts/monitor-proof/record.sh exit
bash artifacts/monitor-proof/record.sh full
```

`frames/*.cast` is the colour recording each still was cut from;
`frames/*.raw` is the same byte stream, written by the recorder.
