# A cloud turn survives the laptop closing (GenLabsAI/star#42)

This folder is the real-run proof, against the live GenLabs API
(`api.genlabs.dev`) and a real cloud machine. No stand-in server.

## The run

| | |
| --- | --- |
| Run | `b6327270-4f7b-4620-9491-9cd0e9834cac` |
| Thread | `e211f693-16a8-406c-9d64-0e35911544c3` |
| Model | `deca-2.6-mini` |
| Client killed | 2026-12-12T09:25:12Z |
| Run ended | 2026-12-12T09:28:23Z, state `done` |
| Events before the client returned | 3 (prompt, first step, first answer) |
| Events written after the client returned | 7 |

## What happened

1. The real `star-core` ran in a 140x45 PTY. `/cloud` turned cloud mode on,
   and the prompt asked the cloud agent to run two commands, the second
   with a 45 second sleep.
2. Star minted the run, the account showed it as `running`, and the first
   step (`CLOUD-STEP-ONE`) landed in the thread. Then the client process
   was killed with `kill -9`; `ps` shows only a zombie (frame 4).
3. For the next 60 seconds the account did not move: the run stayed
   `running` and the thread stayed at sequence 3 (frames in `real-run.txt`).
   The transcript is written by the client that watches the turn, so a
   turn with no client records nothing new. The cloud machine keeps
   running and keeps every frame it produced.
4. Star was started again, `/cloud work` listed the same run as `running`
   (frame 6), and opening it re-attached to the live cloud session with
   `acp_resume` from sequence 3. The account went from 3 to 10 events in
   six seconds (frame 7), the agent finished the second step, and the run
   was recorded `done` (frame 8).

The last frame shows the whole turn in the reopened app: the prompt, the
orb setup lines, both command results, and the final `DONE`.

One honest blemish in the transcript: the second command's first attempt
is marked `ERROR Interrupted`, because the bridge cancels the in-flight
tool when the viewer leaves. After the re-attach the agent ran it again
and reported both outputs. Nothing was lost, but that line is real.

## What changed in this branch

- `internal/cloud/runner.go` — `relayTurn` takes a `relayStart` (sequence,
  prompt already sent) so a connection can resume past applied frames;
  `ResumeCloudSession` re-attaches to a live cloud session and streams the
  rest of the turn into the message store.
- `internal/threads/work.go` — `LastSequenceFor` (where this machine's
  transcript stops) and `ActiveRun` (is the newest run still open).
- `internal/threads/recorder.go` — `FinishAccountRun`, so the client that
  watches a re-attached turn end settles the run instead of leaving it
  `running` for ever.
- `internal/workspace/app_workspace_cloudwork.go` — opening a cloud turn
  whose newest run is still open re-attaches in the background.

## What is not proven

- **A turn that finishes with nobody watching.** The backend pauses the
  turn when the viewer goes and resumes it when a viewer asks. The work is
  kept, not lost, and it finishes as soon as the app comes back; it does
  not race to the end while the laptop is shut. That needs a bridge that
  runs detached, which is GenlabsAPI's side.
- **Two windows on one live turn.** Only the close-and-reopen case was run.

## Files

- `real_run.py` — the harness: start, kill, watch, reopen, check.
- `real-run.txt` — the timestamped log and the eight screen frames.
- `frames/owner-06.png`, `frames/owner-08.png` — the list and the finished
  turn, rendered from `grids/`.
- `account-transcript.txt` — every event of the thread, read from the API.
- `result.json` — run id, thread id, counts, start and end.
- `resume_probe.py` — the check that proved the runner was alive while the
  client was gone: it re-created the ACP session for the chat, got
  `reused: true`, and saw the buffered frames replayed.
