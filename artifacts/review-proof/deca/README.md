# Code review in the real TUI, on `deca-2.6-mini`

This is a recording of the `internal/review` feature running through the real Star
TUI: the binary built from this branch, a real pty at 140x45, real key bytes, and
the real model endpoint this repository's `internal/cloud/baseurl.go` names.

- `review-deca.mp4` — 56.1s, 449 frames, 1280x1080, 8 fps
- `review-deca.gif` — the same run, 3.8 MB
- `stills/` — one PNG per labelled moment (`01-startup.png` … `16-too-large.png`)
- `run4/capture.cast` — the asciicast v2 of the raw pty stream (the authority)
- `run4/timeline.json` — every key sent and every frame label, with times
- `run4/frames/` — the pyte screen text at each label
- `run4/meta.json` — size, binary, workdir and the *names* of env vars used
- `run5/` — the wrapping re-capture (see below), same harness at 185x41

## What the run does

The scratch worktree is a fresh git repository with an `AGENTS.md` (so Star does
not start an init turn) and one trivial committed file. The driver then:

| t | frame | what happens |
|---|---|---|
| 10.0s | `01-startup` | clean tree, nothing to review |
| 13.4s | `02-no-changes` | `/review` on a clean tree → "Nothing to review" |
| 19.4s | `03-seeded` | four genuine defects written as uncommitted files |
| 20.3s | `04-palette-open` | the command palette |
| 21.1s | `05-palette-review` | it lists `Review Changes` and `Security Review` |
| 25.7s | `06-review-running` | status bar shows `REVIEWING` |
| 27.9s | `07-review-findings` | 6 findings, severity colour, `file:line` |
| 28.7s | `08-handoff-sent` | `t` handed the selected finding to the main agent |
| 31.9s | `09-handoff-done` | the agent's fix turn ended (10s, 19.2K tokens) |
| 35.4s | `10-rereview-running` | second `/review` |
| 37.5s | `11-rereview-diff` | `2 resolved · 2 new · 4 remaining`, with NEW / STILL OPEN / RESOLVED sections |
| 38.3s | `12-jump-editor` | Enter ran the editor as `+call cursor(15,1) …/handler.go` |
| 45.5s | `14-security-running` | `/security-review` |
| 48.8s | `15-security-findings` | 5 security findings on the same tree |
| 53.2s | `16-too-large` | 293 KB diff refused: "over the 200 KB review limit; nothing was sent" |

## The findings, and which were real

First pass (general review, 6 findings):

| # | finding | verdict |
|---|---|---|
| 1 | `handler.go:14` path traversal: `filepath.Join` does not stop `../` | **real** (planted) |
| 2 | `store.go:22` unchecked error from `os.ReadFile` | **real** (planted) |
| 3 | `store.go:29` off-by-one: `len(out) > n` returns `n+1` | **real** (planted) |
| 4 | `store.go:38` mutex declared, never held | **real** (planted) |
| 5 | `store.go:44` API key written to the log | **real** (planted) |
| 6 | `store.go:12` "unused import `log`" | **noise** — `log` is imported and used at line 44 |

All four planted defects were found. The fifth real finding (the traversal) was
the one handed back; the agent's fix (`filepath.Base` + a `filepath.Dir` check,
plus a `strings` check) is visible in `12-jump-editor`.

Security pass (5 findings) found the same key/secret issues through its own
prompt, and rated the missing mutex as a data race.

Re-review after the handed-off fix: the traversal is **resolved**; the read
error, off-by-one and key logging are **still open**; the mutex finding came back
reworded from "never locked" to "`items` map is read without holding `s.mu`" and
paired as resolved+new rather than remaining — the matcher is heuristic, and that
is the one miss in this run. Two **new** findings are real consequences of the
agent's edit: it added a `strings` check without importing `strings`
(`handler.go:15`, compile error) and introduced a check/use gap (`handler.go:19`).

## The wrapping fix, re-captured (`run5/`)

The first pass shipped a findings dialog whose rows were wider than the box. A
row was truncated to the dialog's content width and then rendered through
`Dialog.NormalItem` / `Dialog.SelectedItem`, which carry `Padding(0, 1)` — and
the severity tag was spliced in by rendering three separately padded segments.
The row came out 2–4 cells wider than the content area, so lipgloss
hard-wrapped its tail mid-word onto a line with no tag, no indent and no
selection background (visible in `stills/07-review-findings.png` and
`stills/11-rereview-diff.png`).

The fix sizes the text block to the content width minus the row style's own
frame, wraps the message with `ansi.Wrap`, and hangs continuation lines from
the tag column; a deep path is shortened from the left so it cannot squeeze
the message, and the dialog is clamped to the drawable area instead of a
30-column floor.

`run5/` is a second real run of the same harness at 185x41 — real pty,
`TERM=xterm-256color`, `COLORTERM=truecolor`, full TUI with the sidebar,
1693x994 PNGs:

| still | what it shows |
|---|---|
| `run5/stills/07-review-findings.png` | 5 findings; messages wrap under the tag column, tags aligned, selection a solid bar |
| `run5/stills/11-rereview-diff.png` | `2 resolved · 1 new · 3 remaining` with NEW / STILL OPEN / RESOLVED, same wrapping |

These two supersede the same-labelled stills in `stills/` (from `run4`), which
show the old wrapping. The rest of `run4` — the other stills and
`review-deca.mp4`/`.gif` — is the pre-fix recording and still shows the old
rows; `run5/capture.cast` is the fixed run.

The same pass fixed the recorder: it decoded each 64 KiB pty read on its own,
so a UTF-8 glyph split across two reads became replacement characters in the
cast (and a stray glyph in a rendered still). The decoder is incremental now,
and `render_cast.py --stills` takes a `--settle` option for the rare screen
that is still mid-repaint at the label instant.

## How it was produced

```sh
export PATH=/tmp/go/bin:$PATH
export GOCACHE=$PWD/bin/gocache GOMODCACHE=$PWD/bin/gomodcache TMPDIR=$PWD/bin/tmp

go build -o bin/star-core .
sh artifacts/review-proof/deca/seed/setup_scratch.sh bin/proof-work

DECA_API_KEY=... bin/venv/bin/python artifacts/review-proof/deca/record_review.py \
  --binary bin/star-core --workdir bin/proof-work \
  --out artifacts/review-proof/deca/run4

PATH=$PWD/bin/venv/bin:$PATH bin/venv/bin/python \
  artifacts/review-proof/deca/render_cast.py \
  artifacts/review-proof/deca/run4/capture.cast \
  artifacts/review-proof/deca/run4/timeline.json \
  --out artifacts/review-proof/deca/review-deca.mp4 \
  --gif artifacts/review-proof/deca/review-deca.gif \
  --stills artifacts/review-proof/deca/stills \
  --title "Star /review on deca-2.6-mini (real TUI, 140x45)"
```

`record_review.py` uses the vendored `record_tui.py` recorder (from the handoff
proof harness), which forks the real binary, resizes a real pty and writes real
key bytes. The renderer feeds the same bytes to pyte and draws the screen.

## Substitutions and limits

These are deliberate; each is visible in the recording.

1. **Bearer API key, not a session cookie.** The model is reached with
   `DECA_API_KEY` against `https://api.genlabs.dev/deca/v1`, the host parsed from
   `DefaultAPIBaseURL` in `internal/cloud/baseurl.go`. A normal Star user talks to
   a session; the review path is identical once the workspace exists.
2. **The Go core, not the `star` launcher.** `bin/star-core` is what the launcher
   execs; the launcher only does install/update work.
3. **`-y` (YOLO).** The handed-off turn must edit and run without a human at the
   keyboard. The status bar says `YOLO MODE` in every frame.
4. **The editor is a stub named `vim`.** `proof-editor.sh` prints its argv and
   exits, so the still shows exactly what the TUI passed. It is named `vim`
   because `x/editor` only adds a line argument for editors it recognises; a real
   vim receives the same `+call cursor(15,1) <file>`.
5. **Commands enter through the palette (Ctrl+P + filter).** In this TUI a leading
   `/` opens the command palette, so the characters land in its filter, not in
   the composer. Pasting `/review internal/review` into the composer goes through
   the same `review.ParseCommand`; both paths are tested.
6. **A scratch repository.** It is a separate git repository under `bin/` (never
   this one), seeded by `seed/seed_scratch.py`; its four defects are written as
   uncommitted files so the review target is "uncommitted changes".
7. **One model, one run.** `deca-2.6-mini`, streaming as the app does. Findings
   differ between runs; this is one honest sample.
8. **An earlier recording hit the unparseable-reply path.** On the first attempt
   during development the model returned prose; the UI showed "The model's reply
   was not valid findings, so nothing was shown" instead of inventing findings.
   The reviewer now re-asks once (and only once) before reporting that error;
   `TestReviewerRepairsOneUnparseableReply` and `TestReviewerAttemptsOnce` pin
   both halves.
