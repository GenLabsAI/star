# Memory keep/discard benchmark

This directory is the evidence behind the extraction gate's thresholds
and its content guards. It holds labelled turn transcripts, not code:
the harness lives in `internal/memory/eval_test.go` and runs the real
`Extractor.Consider` path over them.

The set is 37 transcripts: the 24 original core cases, plus 13 added for
the credential guard and the narration filter. A fixture's `focus` field
keeps the groups apart in the benchmark output.

## Run it

```sh
go test ./internal/memory -run TestMemoryKeepGateEval -v
```

No provider credentials are needed or used. The model's proposed notes
are *scripted in each transcript*, on purpose: this benchmark scores the
gate (admission, note cap, dedupe), which is deterministic, rather than a
model, which is not. See `report.md` for the numbers and that caveat in
full.

`TestMemoryEvalLabelsMatchTranscripts` checks the labels are coherent:
every candidate has a human reason, a kept note names the fact it carries,
and a discarded note carries no new fact.

## The schema

`transcripts.json` is an array of fixtures:

```json
{
  "id": "ci-cache-flag",
  "note": "Why this transcript exists, in one sentence.",
  "trigger": "",                     // "", "failed" or "cancelled"
  "focus": "",                       // "" core, "secret" or "narration"
  "turn": {
    "prompt": "what the user asked",
    "steps": [
      {"name": "bash", "input": "{...}", "result": "...", "is_error": false}
    ],
    "reply": "what the agent said"
  },
  "existing": [                       // notes already in the store
    {"name": "db-port", "body": "Local Postgres listens on 5432."}
  ],
  "candidates": [
    {
      "name": "go-test-count-flag",
      "body": "The note the model proposed.",
      "replace": false,
      "concept": "go-test-count-1",
      "keep": true,
      "type": "",                     // "", "narration", "secret" or "restatement"
      "duplicate": false,
      "why": "why a human says this is worth remembering"
    }
  ]
}
```

Labels:

- **`keep: true`** with a `concept`: the note carries a fact worth
  remembering. Several candidates may share a concept; storing one is
  enough, so the second copy counts as a duplicate rather than a second
  win.
- **`keep: false`** with `duplicate: true`: the fact is already known
  (in `existing`, or saved earlier in the turn). Dedupe should drop it.
- **`keep: false`** without `duplicate`: narration, status, a secret or a
  restatement of the code. It should never have been proposed; if the gate
  stores it, it counts as junk. `type` says which kind, so the report can
  count narration and credentials separately and show that each guard
  fired on the right note.
- **`type: "narration"` / `"secret"`** must be `keep: false`. A fixture
  that labels such a note as keepable fails the label check on purpose:
  the guards are supposed to refuse it.

## Adding a transcript

Copy an existing fixture, give it a fresh `id`, and label every candidate.
Keep the turn realistic: real tool names, plausible output, and a reason
for every label. A fixture where the gate is *right* is as useful as one
where it is wrong; the point is coverage of the decisions the gate makes.

The harness requires at least 20 fixtures and unique ids. It also
asserts that the shipped guards store no labelled secret, store no
labelled narration, and cost no labelled fact, so a new transcript that
makes a guard overreach fails the build instead of quietly changing the
numbers.
