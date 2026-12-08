# Monitor proof: the agent watches a process and reports its exit

Issue #45: the `monitor` tool was built, described and tested, but
`allToolNames()` in `internal/config/config.go` omitted it, so
`effectiveToolNames` narrowed it out and `buildTools` dropped it. The agent
could not call it, and a promise to watch a server could not be kept.

Recording the fix end to end showed a second cause: the monitor's output and
exit wakeups were published straight to the wakeup broker, and only scheduled
wakeups had an executor. Nothing turned a monitor wakeup into a turn, so even
an allow-listed monitor would have streamed into a broker no one read.

`frames/` holds stills cut from colour recordings of the real Star binary
driving the real agent loop, the real tool list, the real `monitor` tool, the
real background shell, the real wakeup dispatch and the real Bubble Tea TUI.
The model is a scripted local OpenAI-compatible endpoint (`stub_model.py`):
this machine has no provider credentials, so a real model could not be driven
from here. Everything above the model is production code built from this
worktree; nothing in Star is mocked.

## The frames

| Frame | Caption |
| --- | --- |
| `01-failing-test-before-fix` | Before the fix, in the real TUI: the regression test fails with "monitor is in the coder's configured set but not in its effective set". The request Star sent to the model lists 36 tools and `monitor` is not one of them. |
| `02-watching-the-server` | After the fix: the agent calls `monitor`, the dev server starts in a background shell, and the monitor's first output line comes back as a `<monitor_output>` wakeup the agent answers. |
| `03-exit-reported` | The server process is killed from outside Star. The monitor wakes the agent with `<monitor_exited>`, and the agent reports that the process it was watching is gone. |

## The recordings

`cast.py` runs `bin/star` in a 170x45 pty (1700x1000 pixels) with
`TERM=xterm-256color`, `COLORTERM=truecolor` and `CLICOLOR_FORCE=1`, and
records every byte the TUI writes to an asciinema v2 cast. There is no tmux in
the path and no plain-text capture, so the SGR colour Star emits survives.

`render_cast.py` refuses a cast that carries no SGR colour, replays it through
a terminal emulator, and paints the named screen with JetBrains Mono at
1734x999. The sidebar is the TUI's own. Both recordings report about 1400
truecolor sequences.

`record.sh failure` records the failing test on the tree without the fix.
`record.sh watch` and `record.sh exit` record the watch on the tree with it,
each in its own cast so a later screen can never be mistaken for an earlier
frame. In the exit stage the kill is a `pkill` on the fixture process from
outside the agent, so the exit report can only come from the wakeup the
monitor publishes.

`stub-requests-*.jsonl` is the stub's audit log of every request. In
`stub-requests-failure.jsonl` the `tools` array has no `monitor`; in
`stub-requests-watch.jsonl` it does, and the last request is the one carrying
the `<monitor_exited>` prompt.

## What it does not prove

- **Model judgement.** The stub decides what to call and what to say. It
  cannot show that a real model chooses `monitor` for "tell me if it
  crashes".
- **Permissions.** The fixture allows the tools it needs; the proof does not
  exercise the permission dialog for `monitor`, which starts a background
  shell without a permission check.
- **Several monitors at once,** or output arriving while a turn is running
  (a busy session skips the wakeup, as all wakeups do).

## Re-running it

```sh
python3 -m venv .prooftools && .prooftools/bin/pip install pillow pyte
mkdir -p .prooftools/fonts   # JetBrainsMono-Regular.ttf and -Bold.ttf
git stash push internal/config/config.go   # stage 1 only
bash artifacts/monitor-proof/record.sh failure
git stash pop
bash artifacts/monitor-proof/record.sh watch
bash artifacts/monitor-proof/record.sh exit
```

`frames/*.cast` is the colour recording each still was cut from;
`frames/*.raw` is the same byte stream, written by the recorder.
