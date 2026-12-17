# Steer proof: a message typed into a running turn

Still frames cut from colour recordings of the real Star binary driving the
real agent loop, the real message queue, the real steering path, the real
tool calls and the real TUI. The model is a scripted local
OpenAI-compatible endpoint (`stub_model.py`): this machine has no provider
credentials, so a real model could not be driven from here. Everything
above the model is production code built from this worktree.

## What changed for the user

While a turn runs, the two submit keys mean different things:

- `enter` steers. The message is folded into the running turn and the model
  reads it at its next tool boundary, so it can change course now instead of
  after the work is done. It is never listed as queued, because it is not
  waiting behind anything.
- `alt+enter` queues. The message waits for the turn to end and then runs
  as its own turn. The queue pill shows it as `1 Queued`.

The composer foot says which is which (`enter steers · alt+enter queues`)
whenever a turn is running, so the choice is visible before it is made. A
cloud turn streams from a remote runner with no channel back into it, so a
cloud turn cannot be steered: there the foot says `cloud turn running:
cannot steer, esc cancels`, and a submit keeps the text instead of
pretending it was sent.

## The recordings

`cast.py` runs `bin/star` in a 170x45 pty (a 1700x1000 pixel window) with
`TERM=xterm-256color`, `COLORTERM=truecolor` and `CLICOLOR_FORCE=1`, and
writes every byte the TUI emits to an asciinema v2 cast. There is no tmux
and no plain-text capture, so SGR colour survives.

`render_cast.py` refuses a cast that carries no SGR colour, replays it
through a terminal emulator, and paints the chosen screens with JetBrains
Mono at 1734x999. A still is cut only at the event where the text it is
about is really on screen.

Two recordings, each a fresh process with a fresh workspace and its own
`HOME`:

| Cast | What it exercises |
| --- | --- |
| `frames/steer.cast` | One turn. While its bash tool is running, the user types a correction and presses enter. |
| `frames/queue.cast` | One turn, plus a follow-up held with `alt+enter` until the turn ends. |

The fixture workspace is a tiny Go project with two files on the same
feature: `internal/api/handlers.go` (where the agent starts) and
`internal/auth/session.go` (where the user sends it).

## What the stills show

| Frame | What a person will notice |
| --- | --- |
| `frames/01-steer-mid-turn.png` | The turn is still running: the editor says `Processing...` and the queued pill is absent. Above it, the correction `stop - wrong file, this is the login path, look at internal/auth/session.go instead` sits in the transcript and the next agent line is `Course corrected: dropping the API handlers and following the login path into internal/auth/session.go.` The agent changed course inside the turn, not after it. |
| `frames/01b-steer-finished.png` | The same turn after it ends: the finding it reached in the corrected file, `a refreshed cookie is rejected`. |
| `frames/02-queued-held.png` | The first turn is still running (`Waiting for tool response`, editor `Thinking...`). The composer foot reads `enter steers · alt+enter queues` and the pill reads `1 Queued`: the second message is held, not folded in. |
| `frames/03-queued-runs-after.png` | After the first turn ended, the held prompt ran as its own turn and its answer is in the transcript. |

## The audit trail

`stub-requests.jsonl` is written by the stub for every request, so the
recording can be checked rather than believed. The `kind` field names the
branch the script took:

- `first-bash` — the first prompt; the model holds a slow tool call so the
  user has a window to type.
- `course-corrected-read` — a user message arrived **after a tool result
  in the same turn**, carrying the correction. That can only be steering.
  The request body keeps the correction and the tool result in that order.
- `read-done` — the finding in the corrected file, in a request that still
  carries the correction. A steering instruction stays in the turn's
  conversation, in the position it was typed, instead of lasting one step.
- `no-correction` — the queued recording's turn carried on: nothing was
  folded in.
- `queued-turn` — the held prompt arrived as its own request after the
  first turn's final assistant text, which is what "queued" means.
- `queued-was-steered` — the failure case: a queued message turned up
  inside the running turn. A recording with this line is broken and the
  frame says so on screen.

## Re-running it

```sh
# needs python3 with pyte and Pillow, and a Go toolchain (see .prooftools)
.prooftools/pyenv/bin/pip install pyte pillow
bash artifacts/steer-proof/record.sh
```

`record.sh` uses a throwaway `HOME` and fixture workspaces under
`.proofwork/steer`, so it never touches the real config, this worktree's
`.crush`, or a real project. It builds `bin/star` from the current tree
when the binary is missing, so rebuild it first after a source change.

## What it does not prove

- **Model judgement.** The stub decides what to call and what to say. It
  shows that the message reached the running turn, that it stayed in that
  turn, and that the agent acted on it; it cannot show that a real model
  picks a good new direction.
- **A real provider.** No token counts, latency or cost from a real model.
- **Cloud sessions.** Cloud turns take one prompt per turn and have no
  channel into a turn already streaming, so steering is local (and
  client/server) only; the UI says so rather than pretend.
- **Editing a message already sent** is out of scope.
