# Queue proof: a second message held while the turn runs

Frames cut from one colour recording of the real Star binary driving the
real agent loop, the real message queue, the real queue list and its edit
and remove keys, and the real TUI. The model is a scripted local
OpenAI-compatible endpoint (`stub_model.py`): this machine has no provider
credentials, so a real model could not be driven from here. Everything
above the model is production code built from this worktree.

This is issue #64: type the next message while the agent works, and it
waits in line instead of being lost.

## The recording

`cast.py` runs `bin/star` in a 170x45 pty with `TERM=xterm-256color`,
`COLORTERM=truecolor` and `CLICOLOR_FORCE=1`, and writes every byte the TUI
emits to an asciinema v2 cast. `render_cast.py` refuses a cast that carries
no SGR colour, replays it through a terminal emulator, and paints the
chosen screens with JetBrains Mono at 1734x999. A still is cut only when
the content it is about has been on screen for a moment.

One run: a turn starts, three messages are typed and held with
`alt+enter`, the queue list is opened, one row is removed with `x`, the
next row is moved back to the editor with `e`, and the message left in the
queue runs once the first turn ends.

## The frames

| Frame | What a person will notice |
| --- | --- |
| `frames/01-three-queued-mid-turn.png` | The first turn is still running (`Running 3s...`, the bash call still sleeping). The pill reads `3 Queued` and the footer says `enter steers · alt+enter queues`: all three messages are held, none was folded into the turn. |
| `frames/02-queue-list-selected.png` | The expanded list shows the three prompts in the order they were typed, and `>` marks the selected row. The footer names `x` remove and `e` edit. |
| `frames/03-queued-removed.png` | After `x`, the selected prompt is gone: the pill reads `2 Queued` and the status line says `Removed the queued message.` |
| `frames/04-queued-edit-back-in-editor.png` | After `e`, the next prompt is gone from the queue and its text is back in the editor, ready to change and send again. The pill reads `1 Queued`. |
| `frames/05-queued-runs-after.png` | The first turn ended and the prompt that was left queued ran as its own turn: `Queued message ran as its own turn: added the CHANGELOG entry under Unreleased.` |

## The audit trail

`stub-requests.jsonl` holds one line per model request, so the recording
can be checked:

- `first-bash` - the first prompt; the model holds a slow tool call so the
  user has a window to queue and edit.
- `no-correction` - the running turn carried on with nothing folded in.
- `queued-turn` - the held prompt arrived as its own request after the
  first turn's assistant text. The two prompts that were removed and
  edited never arrived at all.

## What it does not prove

- **Model judgement.** The stub decides what to say. It shows what reached
  the model and when; it cannot show that a real model uses a queued
  prompt well.
- **A real provider.** No token counts, latency or cost.
- **Star Desktop.** The desktop app is Paseo, and its queue lives in its
  own composer; this recording covers the terminal only.
- **Failure and stop notices.** Covered by tests in
  `internal/ui/model/queue_edit_test.go`, not by a frame.

## Re-running it

```sh
# python3 with pyte and Pillow, the JetBrains Mono fonts, and a Go toolchain
python3 -m venv .prooftools/pyenv
.prooftools/pyenv/bin/pip install pyte pillow
mkdir -p .prooftools/fonts
curl -o .prooftools/fonts/JetBrainsMono-Regular.ttf \
  https://raw.githubusercontent.com/JetBrains/JetBrainsMono/master/fonts/ttf/JetBrainsMono-Regular.ttf
curl -o .prooftools/fonts/JetBrainsMono-Bold.ttf \
  https://raw.githubusercontent.com/JetBrains/JetBrainsMono/master/fonts/ttf/JetBrainsMono-Bold.ttf
bash artifacts/queue-proof/record.sh
```

`record.sh` uses a throwaway `HOME` and a fixture workspace under
`.proofwork/queue`, so it never touches the real config or this worktree's
`.crush`.
