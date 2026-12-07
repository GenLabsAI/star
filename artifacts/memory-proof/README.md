# Memory proof: save in one session, recall in the next

`frames/` holds stills cut from one colour recording of the real Star
binary driving the real agent loop, the real `memory` tool and credential
guard, the real knowledge store and the real TUI. The model is a scripted
local OpenAI-compatible endpoint (`stub_model.py`): this machine has no
provider credentials, so a real model could not be driven from here.
Everything above the model is production code built from this worktree;
nothing in Star is mocked.

## The recording

`cast.py` runs `bin/star` in a 170x45 pty with `TERM=xterm-256color`,
`COLORTERM=truecolor` and `CLICOLOR_FORCE=1` in its environment, and
writes every byte the TUI emits to an asciinema v2 cast
(`frames/memory.cast`). There is no tmux in the path and no plain-text
capture: the cast is the terminal stream, so SGR colour survives.

`render_cast.py` refuses a cast that carries no SGR colour, replays it
through a terminal emulator, and paints the chosen screens with JetBrains
Mono at 1734x999. A still is cut only when the content it is about has
been on screen for a moment, so a half-drawn dialog is not captured.

## What the stills show

| Frame | What it is |
| --- | --- |
| `01-memory-tool-called` | Session one: the agent calls `memory` and the expanded call shows the note's body, name and scope, with the tool's reply below it. |
| `02-memory-dialog` | `/memory`, the note opened: scope, date, the ageing line (`Read 1 time(s)... nothing is ageing`), and the body on sentence line breaks. |
| `03-recalled-in-next-session` | Session two (`ctrl+n`, empty transcript), asked a question that never mentions tests or memory. The answer comes from the note injected at session start. |
| `04-credential-guard-refusal` | The user offers a key-shaped string; `memory save` is refused with `Refused: the note contains what looks like a provider API key, so nothing was stored.` The TUI elides the tail of that one-line error. |
| `05-eval-numbers` | The benchmark, run by the agent as a bash tool call: `go test ./internal/memory -count=1 -run TestMemoryKeepGateEval -v`, its real output in the tool's result block. |

## The audit trail

`stub-requests.jsonl` is written by the stub for every request, so the
recording can be checked rather than believed:

- `kind: save` - session one's prompt had no note.
- `kind: recall` - session two's prompt carried the note, and the user's
  message was `"how should I run the tests here?"`.
- `kind: save-secret` then `refused-ack` - the tool result handed back to
  the model begins `Refused:`, so the guard, not the model, decided.

`knowledge/` is a copy of the store the sessions read and wrote, taken
when the recording ended; it holds the test note and no `staging-key`.

## What it does not prove

- **Model judgement.** The stub decides what to call and what to say. It
  cannot show that a real model picks good notes, phrases them well, or
  respects the save/search guidance.
- **The whole refusal sentence.** `toolErrorContent` truncates a failed
  tool's message to one line, so the frame shows the refusal up to
  `Memory is a plaintext…`. The rest is in `internal/memory/content.go`.
- **Cost against a real provider.** One extraction call per qualifying
  turn; no token counts or latency from a real model.
- **Global scope.** The recording exercises repo-scoped notes only.
- **Concurrency.** One session at a time, one process.

The parts a stub cannot prove are covered by tests instead:
`go test ./internal/memory` and the two end-to-end tests in `internal/app`
(`TestMemorySurvivesIntoTheNextSession`,
`TestFinishedTurnIsCapturedWithoutAsking`).

## Re-running it

```sh
# needs python3, Pillow, pyte and a Go toolchain (see .prooftools)
python3 -m venv .prooftools && .prooftools/bin/pip install pillow pyte
bash artifacts/memory-proof/record.sh
```

`record.sh` uses a throwaway `HOME` and a fixture workspace with its own
git repository, so it never touches the real config, this worktree's
`.crush`, or a real project. It records, then renders, then prints the
colour count of the cast (`colour: N SGR colour sequences (...)`) before
the stills, so a colourless recording fails loudly instead of being
rendered.
