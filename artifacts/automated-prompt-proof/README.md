# Automated prompts proof: a wakeup never reads as something you typed

Issue #53: a prompt Star sends by itself — a scheduled wakeup, a yeehaw
prompt, a webhook trigger — drew exactly like a prompt the person typed, so
the transcript could not tell who said what.

## What the fix does

- Star marks the prompt where it is created, not by matching its text.
  `WakeupScheduler.execute` stamps the context with
  `message.WithAutomatedPrompt`; the yeehaw autopilot sets `Automated` on its
  queued call; the one-off `star wakeup trigger` path marks its context too,
  and the cloud turn carries that marking onto the local message it stores.
- The mark lands on the stored text part (`"automated": true`), so a reloaded
  session draws the same way and an exported transcript still names the
  sender.
- `UserMessageItem` draws a marked block muted, with a right-aligned
  `Automated` badge above the text. The badge is text, so it survives a
  screenshot and a colour-blind reading.
- A typed message takes exactly the path it took before.

## The live run (`live_proof.py`)

One real Star TUI, one real scheduler, no seeded messages:

1. The real `star-core` creates its own SQLite store, then leaves cleanly.
2. The TUI starts. The person's prompt is typed into the composer; the
   scripted model answers it and calls the real `schedule_wakeup` tool, which
   stores a durable `@every 20s` wakeup with a prompt no person typed.
3. The schedule fires on its own. Star runs the wakeup prompt; the model
   answers it and cancels the schedule with the same tool.
4. Frames are cut from the screen the real binary painted, and the saved
   transcript is read back with `star-core session show` (human and JSON).

The model is a scripted local OpenAI-compatible endpoint (`stub_model.py`):
this machine has no provider credentials. Everything else — the scheduler,
the wakeup dispatcher, the agent loop, the tool, the store, the transcript
and the TUI — is the binary built from this worktree.

| File | What it shows |
| --- | --- |
| `01-typed-prompt-1700x1000.png` | A prompt typed into the composer, answered. The wakeup toast says it will fire in 12s. No badge anywhere. |
| `02-automated-prompt-1700x1000.png` | The same thread after the schedule fired: the wakeup prompt is muted, badged `Automated` at its top right, and answered. The typed prompt above it is unchanged. |
| `saved-transcript.txt` | `star-core session show` on the same session: the badge is drawn in the saved transcript too. |
| `saved-transcript-plain.txt` | The same output with colour removed, so the badge is visible as text. |
| `saved-transcript.json` | `star-core session show --json`: the typed part has no marker, the wakeup part has `"automated": true`. |
| `screen-typed.txt`, `screen-both.txt` | The captured screen text for each frame. |
| `stub-requests.jsonl` | Every request the model received: the typed prompt, then the wakeup prompt, with no help from the recorder. |
| `checks.txt` | The ten assertions the script makes, all passing. |

Re-run it with:

```sh
python3 -m venv .prooftools && .prooftools/bin/pip install pyte pillow
go build -o bin/star-core ./main.go
.prooftools/bin/python artifacts/automated-prompt-proof/live_proof.py \
  bin/star-core artifacts/automated-prompt-proof
```

## The seeded proof (`make_proof.py`)

The frames from the first fix stay: `automated-wakeup-1700x1000.png`,
`automated-yeehaw-1700x1000.png` and `automated-narrow-80cols-1700x1000.png`
seed the parts JSON the agent writes into Star's own store, so they show the
renderer at a width and a session shape the live run does not reach.

## What it does not prove

- **Model judgement.** The stub decides what to say and when to schedule. It
  does not show that a real model schedules a wakeup on its own.
- **A long-lived real model run.** The wakeup is 20 seconds out; a cron
  wakeup a day out uses the same executor and the same marking.
- **The cloud turn.** `AgentRunCloud` keeps the marking across the hop and a
  unit test covers the stored part, but no cloud runner was reached here.
