# Monitor proof: Star shows a watch as a status line and wakes on exit

Issue #45: the agent can watch a long-running command, but the owner saw the
wrong thing while it waited.

On the base commit `98d7f0acb`, the raw `<monitor_output>` / `<monitor_exited>`
user messages of the first implementation were already gone: an earlier change
had moved the watch into a bottom-right toast. Two gaps remained, and the
recordings in `before/` show both:

- The transcript kept a collapsed generic `Monitor` row. The status
  `Star is monitoring a command` lived in a dialog toast, not in the thread.
- The exit came through a hidden wakeup. When the command exited while a turn
  was running (for example while Star was answering a question asked during the
  watch), the wakeup was skipped as busy and the agent never came back.

`after/` holds the same three stages on this branch:

- The monitor call keeps its own line in the transcript. It reads
  `Star is monitoring a command` while the command runs, then
  `Star watched a command` with the exit status and output. It is not a
  dialog, not a message in the user's voice and never an XML tag.
- The exit reaches the agent as a background job report, the same path a
  finished `bash` background job takes. A busy session folds the report into
  the running turn or runs it next, so a question asked at the wrong moment
  cannot lose the wakeup.
- A run that cannot report the exit says so in the tool result immediately,
  instead of promising a wakeup it cannot make.
- The composer stays focused while the command runs, because no dialog is open.

The frames are cut from colour recordings of the real Star binary driving the
real agent loop, the real tool list, the real `monitor` tool, the real
background shell, the real job report and the real Bubble Tea TUI. The model is
a scripted local OpenAI-compatible endpoint (`stub_model.py`): this machine has
no provider credentials, so a real model could not be driven from here.
Everything above the model is production code built from the worktree; nothing
in Star is mocked.

## The frames

| Stage | Before (`before/`) | After (`after/`) |
| --- | --- | --- |
| `line.png` | The thread shows a collapsed `Monitor` row; `Star is monitoring a command` is only in a bottom-right toast (`Running for 5s`). | The thread shows `● Star is monitoring a command`, the command and `Running`. No toast. |
| `question.png` | `Which port is it on?` is typed and answered while the toast counts. | `Which port is it on?` is typed and answered while the transcript line still says `Running`. |
| `wake.png` | The server is killed while Star is busy answering the question. The toast turns into `Star watched a command`, but no agent reply follows: the wakeup was dropped. | The server is killed while Star is busy. The line becomes `Star watched a command · Finished after 3s · Exit code 143`, then a `Job Report` arrives and the agent reports the exit on its own. |

## The recordings

`cast.py` runs the Star binary in a 170x45 pty (1700x1000 pixels) with
`TERM=xterm-256color`, `COLORTERM=truecolor` and `CLICOLOR_FORCE=1`, and
records every byte the TUI writes to an asciinema v2 cast. There is no tmux in
the path and no plain-text capture, so the SGR colour Star emits survives.

`render_cast.py` refuses a cast that carries no SGR colour, replays it through
a terminal emulator, paints the named screen with JetBrains Mono on the 170x45
grid, then scales the bitmap to exactly 1700x1000.

`record.sh line|question|wake` records one stage. In the wake stage the stub
delays the answer to the mid-run question so the watched command can be killed
while the session is busy; the kill is a `pkill` on the fixture process from
outside the agent, so the exit line and the report can only come from the
monitor.

`stub-requests-*.jsonl` is the stub's audit log of every request. In
`stub-requests-before-wake.jsonl` there are only the title, start-monitor,
watch-started and midrun-answer requests: no exit request ever arrives. In
`stub-requests-after-wake.jsonl` the last request is `monitor-exited` and
its user message is the `<job-report>` — the hidden prompt never appears on
screen.

## What it does not prove

- **Model judgement.** The stub decides what to call and what to say. It does
  not show that a real model chooses `monitor` for "tell me if it crashes" or
  answers the mid-run question well.
- **Permissions.** The fixture allows the tools it needs. `monitor` starts a
  background shell without a permission prompt; that predates this change.
- **Several monitors at once.** Each monitor keeps its own line, but the proof
  runs one at a time.
- **A released binary.** This work is on a branch, not merged and not
  released, so the binary in `after/` is built from the branch.

## Re-running it

```sh
python3 -m venv .prooftools && .prooftools/bin/pip install pillow pyte
# Put JetBrainsMono-Regular.ttf and JetBrainsMono-Bold.ttf in .prooftools/fonts.

# Build the before binary from the base commit and the after binary from HEAD.
git worktree add /tmp/star-before 98d7f0acb
(cd /tmp/star-before && go build -o /tmp/star-before/star ./main.go)
go build -o bin/star ./main.go

for stage in line question wake; do
  STAR_PROOF_BIN=/tmp/star-before/star \
  STAR_PROOF_TAG=before- \
  STAR_PROOF_OUT="$PWD/artifacts/monitor-proof/before" \
  STAR_PROOF_FRAMES="$PWD/artifacts/monitor-proof/frames-before-$stage.json" \
    bash artifacts/monitor-proof/record.sh "$stage"
  STAR_PROOF_BIN="$PWD/bin/star" \
  STAR_PROOF_TAG=after- \
  STAR_PROOF_OUT="$PWD/artifacts/monitor-proof/after" \
  STAR_PROOF_FRAMES="$PWD/artifacts/monitor-proof/frames-after-$stage.json" \
    bash artifacts/monitor-proof/record.sh "$stage"
done
```

`before/*.cast` and `after/*.cast` are the colour recordings each still was
cut from; `*.raw` is the same byte stream, written by the recorder.
