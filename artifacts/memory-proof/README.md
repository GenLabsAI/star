# Memory proof: save in one session, recall in the next

`memory-proof.gif` is a recording of the real Star binary driving the real
agent loop, the real `memory` tool, the real knowledge store and the real
TUI. Ten frames, about 27 seconds.

The model is a scripted local OpenAI-compatible endpoint
(`stub_model.py`). This machine has no provider credentials and no browser,
so a real model could not be driven from here. Everything above the model is
production code built from this worktree; nothing in Star is mocked.

## What the recording shows

| Frame | What it is |
| --- | --- |
| 1 | Session one: the user states a fact worth keeping, in their own words. |
| 2 | The agent called its `memory` tool. The note is a markdown file at `.crush/knowledge/test-commands.md`. |
| 3 | `/memory` in the TUI: what the agent remembers, repo and global entries. |
| 4 | The note, read back verbatim, with its scope and date. |
| 5 | Session two: a new session (`ctrl+n`) with an empty transcript. |
| 6 | A question that never mentions tests, the note, or remembering anything. |
| 7 | The answer. It cites the note's first line, which could only reach the model through the note injected at session start. |
| 8 | A later turn that runs three read-only commands, with no memory tool call. |
| 9 | No memory tool call, no user request: the turn ends and post-turn extraction runs once on the small model. |
| 10 | The same `/memory` dialog now holds a second note the agent captured on its own. |

## The audit trail

`stub-requests.jsonl` is written by the stub for every request, so the
recording can be checked rather than believed:

- `kind: save`, `system_has_note: false` - session one's prompt had no note.
- `kind: recall`, `system_has_note: true` - session two's prompt carried the
  note, and the user's message was `"how should I run the tests here?"`.
- `kind: memory-extraction` - one extraction request, after the exploratory
  turn, and the resulting `workspace-layout.md` in `knowledge/`.

`knowledge/` is a copy of the store both sessions read and one of them
wrote, taken when the recording ended.

## What it does not prove

- **Model judgement.** The stub decides what to call and what to say. It
  cannot show that a real model picks good notes, phrases them well, or
  respects the save/search guidance. That is prompt work plus the gating
  described in `docs/memory.md`; it needs a real provider to evaluate.
- **Cost against a real provider.** The recording shows one extraction call
  per qualifying turn; it cannot show token counts or latency on a real
  model.
- **Global scope.** The recording exercises repo-scoped notes only. Global
  scope is covered by tests.
- **Editing in the dialog.** The dialog reads and forgets; editing a note is
  done by asking the agent or editing the file.
- **Concurrency.** One session at a time, one process.

The parts a stub cannot prove are covered by tests instead:
`go test ./internal/memory` and the two end-to-end tests in
`internal/app` (`TestMemorySurvivesIntoTheNextSession`,
`TestFinishedTurnIsCapturedWithoutAsking`).

## Re-running it

```sh
# needs tmux, python3, Pillow and pyte
go build -o bin/star ./main.go
PORT=8983 bash artifacts/memory-proof/record.sh
python3 artifacts/memory-proof/render_frames.py
python3 artifacts/render_flow.py artifacts/memory-proof/flow.json
```

`record.sh` uses a throwaway `HOME` and workspace, so it never touches the
real config or a real project. Each frame is captured twice: `frames/*.txt`
(tmux's plain rendering, used to draw the PNGs) and `frames/*.ansi` (the
raw escape stream, kept so the recording can be replayed elsewhere).
