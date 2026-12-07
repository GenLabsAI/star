# The extraction gate, measured

This is the before/after record for the keep/discard gate that runs after
a turn. It covers 24 labelled transcripts and the three thresholds that
decide what is stored: `MinSteps`, `MaxNotes` and the dedupe similarity
threshold.

## How to read this

**The model is scripted.** This environment has no provider credentials,
so each transcript carries the notes a model proposed for that turn. The
harness (`internal/memory/eval_test.go`) feeds those proposals through the
real `Extractor.Consider` path: admission, cap, name validation, dedupe,
scope and save. The numbers below therefore measure **the gate**, not a
model. They cannot tell you whether a particular small model proposes good
notes; they can tell you what the gate does with what it is handed.

The transcripts and labels are hand-written by one engineer, not crowd
labelled. They are realistic turns from a Go repository of this shape,
but 24 turns is a small set and the conclusions are sized accordingly.

## What is counted

Every candidate note in a transcript is labelled by a human:

- **kept** — it carries a fact worth remembering (a `concept`).
- **duplicate** — the fact is already known, so dedupe should drop it.
- **junk** — narration, status or a secret: it should never have been
  proposed.

From that:

| Number | Meaning |
| --- | --- |
| recall | kept facts stored / kept facts labelled |
| dedupe precision | kept / (kept + duplicates stored) |
| gate F1 | harmonic mean of the two above |
| end-to-end precision | kept / all stored, junk included |
| turn precision | keepable turns admitted / all turns admitted (model-call cost) |
| turn recall | keepable turns admitted / keepable turns that exist |

Junk is kept out of the gate score on purpose. No admission floor, note
cap or similarity threshold can tell "fixed the typo" from knowledge;
folding it in would tune `MaxNotes` down to suppress the model instead of
measuring the gate. It is reported separately, and it is the largest
remaining precision problem (see below).

## Before and after

```sh
go test ./internal/memory -run TestMemoryKeepGateEval -v
```

| | before | after |
| --- | --- | --- |
| `MinSteps` | 3 | 3 |
| `MaxNotes` | 2 | **3** |
| dedupe `Similar` | 0.60 | 0.60 |

| measure | before | after | change |
| --- | --- | --- | --- |
| note recall | 0.69 (9/13) | **0.77 (10/13)** | +1 fact |
| dedupe precision | 1.00 | 1.00 | none |
| gate F1 | 0.82 | **0.87** | +0.05 |
| end-to-end precision | 0.56 (9/16) | 0.59 (10/17) | +0.03 |
| stored narration (junk) | 7 of 16 | 7 of 17 | same notes |
| turn precision / recall | 0.75 / 0.75 | 0.75 / 0.75 | none |

The one fact gained is `db-seed-required`: in `junk-first-db` the model
proposed a narration note first, then two real traps. At a cap of two, the
narration used one slot and the third note was dropped. At three all three
are offered, the narration is still stored (a content problem, not a cap
problem), and both traps survive.

The three facts still missed are all admission rules, not thresholds:

- `two-step-cgo` — a real CGO constraint in a two-call turn (see
  `MinSteps` below).
- `single-step-memory` — a real machine trap in a one-call turn.
- `failed-deploy` — a real deploy prerequisite in a turn that failed.

## Why each threshold sits where it does

### `Similar` 0.60 — unchanged, confirmed

Measured at `MinSteps=3, MaxNotes=3`:

| threshold | recall | dedupe precision | what happened |
| --- | --- | --- | --- |
| 0.45 | 0.69 | 1.00 | drops `staging-db-sslmode`, a genuinely new fact that shares 0.50 of a short existing note's vocabulary |
| 0.50 | 0.69 | 1.00 | same loss |
| 0.55 | 0.77 | 1.00 | correct |
| **0.60** | **0.77** | **1.00** | correct |
| 0.70 | 0.77 | 1.00 | correct |
| 0.80 | 0.77 | 0.91 | stores `go-tests-must-use-count`, a 0.71 paraphrase of an existing note |

0.60 is in the middle of the plateau: low enough to catch the paraphrase,
high enough not to swallow a new fact that reuses an old note's words.
Nothing here justifies moving it.

### `MaxNotes` 2 → 3 — changed

At 2, a real turn with three distinct traps lost one because a narration
note was proposed first. At 3 the recall gain costs no duplicate and adds
no narration note (the narration was already stored at 2). Three notes per
turn is still a hard cap; the extraction prompt already tells the model
that most turns produce nothing.

### `MinSteps` 3 — unchanged after measurement

| setting | note recall | end-to-end precision | turn precision | junk stored |
| --- | --- | --- | --- | --- |
| 3 (shipped) | 0.77 | 0.59 | 0.75 | 7 |
| 2 | 0.85 | 0.55 | 0.62 | 9 |
| 1 | 0.92 | 0.57 | 0.58 | 9 |

Lowering to 2 would catch the two-call CGO trap, but in this set it also
admits three ordinary two-call turns (a rename, a formatting fix, a quick
test run) that buy a model call and two narration notes for that one fact.
At 1, every single-command lookup qualifies. The trade is real and close:
if the priority is never missing an environment trap, 2 is defensible. It
was not taken here because the same measurement says it makes the store
noisier, which is the failure mode the feature exists to avoid. The
benchmark is checked in so this can be revisited with a different
priority, or with a larger transcript set, without redoing the work.

## What is not a threshold problem

1. **The gate has no content filter.** 7 of 17 stored notes (41%) were
   narration the extraction prompt explicitly asks the model not to
   propose. Every threshold change that "improved" precision did so by
   keeping fewer notes, not by recognising noise. The fix is a content
   check (for example, a rule against notes that only report the turn's
   actions, and a secret guard), not a different number. This is the
   largest open quality gap.
2. **Failed turns are skipped outright.** One of 13 keepable facts, a
   deploy key that is not set, appeared only in a failed turn. Admitting
   failed turns needs a semantic rule that separates "the failure is the
   lesson" from "the turn failed", which the transcript set can measure but
   this task did not change.
3. **One-call turns** carry a real trap in this set. Catching them costs a
   model call on almost every lookup, so the current floor stands.

## Limitations

- 24 transcripts, one repository domain (Go backend/build tooling), one
  labeller.
- The scripted proposals are plausible but hand-written; a real small
  model's proposal distribution will differ, and the junk rate here is a
  design input, not a measurement of any provider.
- Note counts are micro-averaged across transcripts: one big turn counts
  no more than one small one, but a turn with three facts contributes
  three.
- The harness needs a Go toolchain but no credentials, no network and no
  model.
