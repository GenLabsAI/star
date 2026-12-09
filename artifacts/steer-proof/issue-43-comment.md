## Steer a running turn instead of queueing behind it

Branch: `freebuff/d5541f1ddab756a66d8149ba` (not `main`).

### What a person will notice

- **Type while the agent works, press enter:** the message goes into the
  turn. The agent reads it at its next tool call. In the first frame it
  starts in `internal/api/handlers.go`, the user types "stop - wrong file,
  this is the login path, look at internal/auth/session.go instead", and the
  next agent line is "Course corrected…" while the turn is still running.
  The composer foot says `enter steers · alt+enter queues` so the behavior
  is visible before the key is pressed.
- **Press `alt+enter` to queue:** the message is held, the pill reads
  `1 Queued`, and the turn keeps going without it. It runs as its own turn
  when the first one ends (third and fourth frames).
- **Cloud sessions:** a cloud turn cannot be steered. The remote runner
  takes one prompt per turn and has no channel into a turn already
  streaming. The foot says `cloud turn running: cannot steer, esc cancels`,
  and a submit keeps the text in the editor and says why, instead of
  pretending the key did something.
- Nothing is dropped, duplicated or reordered: a held prompt never also
  arrives as steering, a steered prompt is never listed as queued, and a
  prompt that lands exactly as the turn ends runs as its own turn.

### The frames

170x45 cells in a pty (1700x1000 px), sidebar visible, one caption each.
The binary is built from this branch. The model is a scripted local
OpenAI-compatible endpoint, because this machine has no provider
credentials; the agent loop, the message queue, the steering path, the tool
calls and the TUI are the real code.

1. `artifacts/steer-proof/frames/01-steer-mid-turn.png` — the correction
   and "Course corrected…" while the turn is still running.
2. `artifacts/steer-proof/frames/01b-steer-finished.png` — the same turn
   after it ends, with the finding in the corrected file.
3. `artifacts/steer-proof/frames/02-queued-held.png` — `alt+enter` held the
   message: `1 Queued`, turn still running, foot names both keys.
4. `artifacts/steer-proof/frames/03-queued-runs-after.png` — the held
   message ran as its own turn after the first one ended.

`artifacts/steer-proof/stub-requests.jsonl` is the audit trail: the
`course-corrected-read` line carries the correction after a tool result in
the same turn (that can only be steering), and `queued-turn` carries the
held message as a new turn. A `queued-was-steered` line would mean the
recording is broken. `artifacts/steer-proof/README.md` has the details.

### What I ran

- `go test ./internal/agent -count=1` — includes four new tests: the
  steer/queue split at a real tool boundary, the race where the turn ends
  as the message arrives (delivered exactly once, never lost), the queue
  partition, and the context default.
- `go test ./internal/ui/model -count=1` — includes new tests for the
  send/queue decision (busy enter steers, busy `alt+enter` queues, idle
  enter starts a turn, cloud says it cannot steer) and for the composer
  hint text.
- `go test ./internal/workspace -count=1`
- `go build ./...`
- `bash artifacts/steer-proof/record.sh` — the pty recordings above.

### What I did not cover

- A real model and a real provider. The stub decides what to call and what
  to say; it cannot show that a real model picks a good new direction.
- Cloud steering. It is not possible through the current cloud runner, so
  the UI says so rather than queueing on the user's behalf.
- Editing a message that was already sent stays out of scope.
- `go vet ./internal/backend` fails at this branch head: its test fakes are
  missing `SmallModel` on `agent.Coordinator`. That is pre-existing on
  `main` and unrelated; I left it alone.
