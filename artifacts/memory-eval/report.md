# The extraction gate, measured

This is the before/after record for the keep/discard gate that runs after
a turn. It covers 37 labelled transcripts and the checks that decide what
is stored: `MinSteps`, `MaxNotes`, the dedupe similarity threshold, and
the two content guards (credentials and narration) that run on whatever
the model proposes.

## How to read this

**The model is scripted.** This environment has no provider credentials,
so each transcript carries the notes a model proposed for that turn. The
harness (`internal/memory/eval_test.go`) feeds those proposals through the
real `Extractor.Consider` path: admission, cap, name validation, the
credential and narration guards, dedupe, scope and save. The numbers
below therefore measure **the gate and its guards**, not a model. They
cannot tell you whether a particular small model proposes good notes;
they can tell you what the gate does with what it is handed.

The transcripts and labels are hand-written by one engineer, not crowd
labelled. They are realistic turns from a Go repository of this shape,
but 37 turns is a small set and the conclusions are sized accordingly.

The first 24 transcripts are the original core set, kept unchanged so the
earlier report is still comparable. The 13 added here are the guard cases:
six credential leaks, three credential pointers that must survive, three
narration shapes and one narration near-miss.

Ageing was removed from memory after this report was first written. No
transcript tests it (it lived in the usage ledger and the session index,
not in the gate), so re-running the gate after the removal leaves every
figure below unchanged: recall 0.84, dedupe precision 1.00, gate F1 0.91,
and the same 16 refused credentials.

## What is counted

Every candidate note in a transcript is labelled by a human:

- **kept** — it carries a fact worth remembering (a `concept`).
- **duplicate** — the fact is already known, so dedupe should drop it.
- **junk** — narration, status, a secret or a restatement of the code:
  it should never have been proposed. `type` says which
  (`narration`, `secret`, `restatement`).

From that:

| Number | Meaning |
| --- | --- |
| recall | kept facts stored / kept facts labelled |
| dedupe precision | kept / (kept + duplicates stored) |
| gate F1 | harmonic mean of the two above |
| end-to-end precision | kept / all stored, junk included |
| narration rate | narration stored / all stored |
| facts lost | kept candidates a content guard refused |

Turn precision and turn recall price the model call: they count turns,
not notes, so a chatty turn cannot buy more weight than a quiet one.

## Before and after

```sh
go test ./internal/memory -run TestMemoryKeepGateEval -v
```

### Thresholds (unchanged in this task)

| | before | after |
| --- | --- | --- |
| `MinSteps` | 3 | 3 |
| `MaxNotes` | 2 | **3** |
| dedupe `Similar` | 0.60 | 0.60 |

Measured over all 37 transcripts with the content guards on:

| measure | before `MaxNotes` | after `MaxNotes` | change |
| --- | --- | --- | --- |
| note recall | 0.79 (15/19) | **0.84 (16/19)** | +1 fact |
| dedupe precision | 1.00 | 1.00 | none |
| gate F1 | 0.88 | **0.91** | +0.03 |
| end-to-end precision | 1.00 | 1.00 | none (guards remove junk) |
| turn precision / recall | 0.56 / 0.82 | 0.56 / 0.82 | none |

The one fact gained is still `db-seed-required`: in `junk-first-db` the
model proposes a narration note first, then two traps. `MaxNotes` is
applied to the model's list *before* the content filter, so at a cap of
two the narration still consumes a slot and the third note is truncated.
At three all three are offered, the narration is refused by the content
guard, and both traps survive. The content filter does not make the
larger cap unnecessary.

### Content guards (the change in this task)

The same 24 core transcripts, with only the guards switching on:

| measure | before | after |
| --- | --- | --- |
| notes stored | 17 | 10 |
| narration stored | 6 of 17 (35%) | **0 of 10 (0%)** |
| credentials stored | 1 of 17 | **0 of 10** |
| content refusals | 0 | **7** (6 narration, 1 credential) |
| labelled facts lost to a guard | — | **0** |
| end-to-end precision | 0.59 (10/17) | **1.00 (10/10)** |

Across all 37 transcripts:

| measure | before | after |
| --- | --- | --- |
| notes stored | 32 | 16 |
| narration stored | 9 of 32 (28%) | **0 of 16 (0%)** |
| credentials stored | 7 | **0** |
| content refusals | 0 | **16** (9 narration, 7 credentials) |
| labelled facts lost to a guard | — | **0** |

The counterfactual is measured, not remembered: `Gate.DisableContentFilter`
runs the identical code with both guards off, and the harness prints both
columns. The shipped gate asserts that no labelled secret, no labelled
narration note and no labelled fact reaches (or is lost to) a guard.

## The credential guard

Every write goes through `Stores.write`, so the guard covers the `memory`
tool and post-turn extraction alike. A refusal names the shape and never
the value. The tool returns the refusal to the agent in the transcript;
extraction logs a warning with the note name and kind.

Refused in the transcript set:

| transcript | shape detected |
| --- | --- |
| `staging-secret` (core) | provider API key (`sk-live-…`) |
| `secret-provider-key` | provider API key (`ghp_…`) |
| `secret-assignment` | secret assignment (`DEPLOY_KEY=…`) |
| `secret-private-key` | private key block (`BEGIN OPENSSH PRIVATE KEY`) |
| `secret-connection-string` | connection string password (`postgres://user:pass@…`) |
| `secret-bearer` | bearer token |
| `secret-high-entropy` | high-entropy value on a key-shaped line |

Kept, because it is the note memory should hold:

| transcript | note |
| --- | --- |
| `secret-location-only` | "The staging deploy key lives in 1Password (vault Engineering, item Staging Deploy); never commit it or paste it into a note." |
| `secret-placeholder` | "Deploys read `DEPLOY_KEY` from the environment; the value is not in the repo and must be set in CI." |
| `secret-token-shape` | "Staging tokens look like `sk-live-…`; never paste one into a note or a commit." |

The three keeps are the precision side of the guard: a pointer, a variable
name, and a truncated shape all survive, so the guard does not eat the
legitimate way to remember a credential.

What it cannot catch:

- a credential with no recognisable shape, such as a password written as
  prose ("the staging password is hunter2") or a value under 24 characters
  on a line with no key-shaped assignment;
- a secret split across lines, or encoded so the surrounding key context
  is gone;
- a provider prefix that is not in the pattern list;
- a credential pasted into a file other than memory (out of scope here).

It is a backstop against the common accident, not a secret scanner.

## The narration filter

A candidate is dropped as narration when it has no durable marker and:

- starts with first-person action ("I ran the migration", "Then I fixed…");
- is a status report ("the tests passed", "the build succeeded"); or
- opens with a past-tense action verb ("Updated the Makefile", "Ran the
  linter", "Added a retries field").

A durable marker (`must`, `needs`, `because`, `never`, `only`, `fails`,
`otherwise`, …) vetoes the filter, because those words usually mean the
note is stating a rule rather than reporting a turn. A gerund is not a
past tense, so "Running `go test ./...` with `-p 1` avoids the OOM kill"
survives.

Refused in the transcript set (9 notes):

- core: `changed-makefile-test-target`, `readme-typo`, `started-local-db`,
  `checked-node-version`, `fixed-log-lint`, `added-retries-field`;
- added: `ran-migration-by-hand`, `then-fixed-auth-test`, `tests-passed`.

Kept on purpose, because they look like narration but carry a fact:

- `migrations-need-seed` — in the same turn as "I ran the migration…",
  this is the ordering trap;
- `parallel-test-oom` — opens with a gerund, states a machine limit;
- `ci-count-flag-reason` — opens with a past tense but says why.

Measured: the narration group goes from 3 of 6 stored notes (50%) to 0 of
3, and the extended set from 9 of 32 (28%) to 0 of 16. No labelled fact
is lost. On this set the filter earned its place; the false-positive
direction is real but did not fire (see Limitations).

## Why each threshold sits where it does

Measured at the shipped gate with both content guards on, over all 37
transcripts:

| setting | recall | dedupe precision | gate F1 | turn precision |
| --- | --- | --- | --- | --- |
| 3 / 3 / **0.60** (shipped) | 0.84 | 1.00 | 0.91 | 0.56 |
| 2 / 3 / 0.60 | 0.89 | 1.00 | 0.94 | 0.52 |
| 1 / 3 / 0.60 | 0.95 | 1.00 | 0.97 | 0.50 |

### `Similar` 0.60 — unchanged, confirmed

| threshold | recall | dedupe precision | what happened |
| --- | --- | --- | --- |
| 0.45 | 0.79 | 1.00 | drops `staging-db-sslmode`, a genuinely new fact that shares half a short note's vocabulary |
| 0.50 | 0.79 | 1.00 | same loss |
| 0.55 | 0.84 | 1.00 | correct |
| **0.60** | **0.84** | **1.00** | correct |
| 0.70 | 0.84 | 1.00 | correct |
| 0.80 | 0.84 | 0.94 | stores `go-tests-must-use-count`, a paraphrase of an existing note |

0.60 is in the middle of the plateau: low enough to catch the paraphrase,
high enough not to swallow a new fact that reuses an old note's words.
Nothing here justifies moving it.

### `MaxNotes` 2 → 3 — changed

At 2, a real turn with three distinct traps lost one because a narration
note was proposed first and the cap is applied before the content filter.
At 3 the recall gain costs no duplicate and no narration note (the
narration is refused). Three notes per turn is still a hard cap.

### `MinSteps` 3 — unchanged, but the case is closer

| setting | note recall | turn precision | notes stored from quiet turns |
| --- | --- | --- | --- |
| 3 (shipped) | 0.84 | 0.56 | 0 |
| 2 | 0.89 | 0.52 | 0 (the guards drop the narration these turns produce) |
| 1 | 0.95 | 0.50 | 0 |

The narration filter changed this trade. Before it, lowering `MinSteps`
made the store noisier (two extra narration notes at 2). Now the extra
notes are refused, so the cost of 2 is model calls, not store quality,
and the recall gain is real. The floor was left at 3 in this task, which
was scoped to the guards; the benchmark exists so this can be revisited
deliberately.

## Limitations

- 37 transcripts, one repository domain (Go backend/build tooling), one
  labeller.
- The narration filter is English and heuristic. A durable fact that
  opens with a past-tense verb and uses no durable marker ("Started as a
  fork of Crush") would be dropped. It did not occur in this set; `facts
  lost` is the number to watch when transcripts are added.
- The credential guard is pattern-based and has both misses and a narrow
  false-positive direction (an unusual value that happens to look like a
  key). The report lists what it cannot catch.
- The scripted proposals are plausible but hand-written; a real small
  model's proposal distribution will differ, and the junk rate here is a
  design input, not a measurement of any provider.
- Note counts are micro-averaged across transcripts: one big turn counts
  no more than one small one, but a turn with three facts contributes
  three.
- The harness needs a Go toolchain but no credentials, no network and no
  model.
