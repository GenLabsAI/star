# One-way handoff: a real cloud run, recorded

Proof for the one-way handoff in issue #34. A live Star session on a laptop,
mid-edit with unsaved work, moves to a cloud machine with one action. There is
no way back, and the TUI says so.

- Branch: `feat/handoff-one-way`, based on `origin/main` (`1a7e0a21`).
- Binary: `star-core` built from that branch.
- Recording: real pty, 212x48, 12 frames, 207 s wall clock (2026-12-08).
- Laptop checkout: `GenLabsAI/star` at `origin/main`, with `M NOTES.md`
  (unsaved) and `?? laptop-note.txt` (untracked). A no-op `.agents/setup` is
  present so a cold orb skips install steps; it travels with the handoff.
- Cloud model: `deca-2.6-mini` via Deca.
- Handoff: `ho_9d5db75055aa305ef6aade9be959765c` (1986 tracked, 2 untracked).
- Runner session: `4133828d-7ddc-4a70-b03b-8c2577604855`.

![the cloud edit](stills/11-cloud-edited.png)

## What the user does

`Ctrl+P`, one item: **Hand Off to Cloud**. There is no Cloud Mode toggle, no
"which machine owns this tree" question, no second confirmation. The toast says
where the work now lives, in the same sentence:

> OKAY! This workspace now runs in the cloud (handoff ho_9d5db75055aa305ef6aade9be959765c).
> 1986 tracked and 2 untracked files went up; nothing needs to stay on the laptop.

From then on the session's badge reads `CLOUD · <runner>` and the next prompt
runs on the cloud machine. `/cloud` and `/cloud on` do the same handoff;
`/cloud off` refuses and explains the move is one way. **Push Cloud Work**
(also in the palette) publishes the cloud tree to a branch — it is outbound
only, not a way back to the laptop.

## Frames

| frame | t | what it shows |
| --- | --- | --- |
| `01-laptop-mid-edit` | 4.9 s | a local session on the laptop, mid-edit, unsaved work |
| `02-laptop-tree` | 12.3 s | the unsaved `NOTES.md` edit and untracked `laptop-note.txt` in the TUI |
| `03-palette-open` | 14.8 s | `Ctrl+P` opens the command palette |
| `04-palette-handoff` | 16.8 s | one cloud action: `Hand Off to Cloud` (no Cloud Mode toggle) |
| `05-sent-up` | 19.3 s | the arrival toast: the workspace runs in the cloud, nothing stays on the laptop |
| `06-cloud-badge` | 26.0 s | the session's own `CLOUD` badge after the toast clears |
| `07-cloud-turn-starts` | 38.1 s | the next prompt starts on the cloud machine |
| `08-cloud-working` | 55.9 s | a cold orb boots, clones, applies the handoff |
| `09-cloud-working` | 89.7 s | still applying; same state |
| `10-cloud-working` | 139.7 s | still applying; same state |
| `11-cloud-edited` | 189.6 s | the cloud machine edited `NOTES.md` and created `cloud-note.txt` |
| `12-user-continues` | 200.5 s | the user keeps typing in the same transcript; the badge is still CLOUD |

Every frame is a 1696x1004 render of the 212x48 pty screen, with its caption
baked in at the top. The text snapshots are in `frames/` and the animated
walkthrough is `oneway.gif`.

## What the cloud machine did

The agent's own reply in frame 11, after running `tail -2 NOTES.md && cat
cloud-note.txt`:

```
Command output:

  laptop edit: this line was written on the laptop and never committed.
  cloud edit: this line was written on the cloud machine after the one-way handoff.
  written on the cloud machine after the one-way handoff

Files changed in star/ (/tmp/agent-workspace/star):
  NOTES.md        - appended one line
  cloud-note.txt  - created

Nothing committed or pushed; existing session changes (unstaged NOTES.md edit,
untracked .agents/setup, laptop-note.txt) left untouched.
```

The first line is the unsaved laptop edit, carried up inside the handoff
bundle; the second is the cloud agent's edit on top of it. The orb's setup log
in the same frame shows the bundle applied at `/tmp/agent-workspace/star`.

## The follow-up

Frame 12 shows the user typing the next instruction into the same transcript
("Add one more line...") with the badge still `CLOUD · 4133828d`. The capture
ends while that turn is running, so its reply is not shown here.

## A platform failure this run had to survive

The runner refuses to boot whenever a git credential is attached to the turn:
`initialize` never gets an answer and the relay sits silent. Reproduced
headlessly with both the real `GITHUB_TOKEN` and a dummy token, and in the TUI;
the identical turn starts fine when no token is sent. That is a platform-side
failure, not the handoff.

For this branch, `RunCloudSession` now retries once without the credential:

```
01:00:47 INFO  Cloud session created  5ee2e9b4-...
01:02:01 WARN  Cloud runner did not start with a git token; retrying without one
01:02:10 INFO  Cloud session recreated without a git token  4133828d-...
```

The consequence is honest: a turn started this way has no push credential, so
`/cloud push` cannot publish it. The move and the cloud edit are unaffected.

## Proven, and not proven

Proven by this recording: one action with no dialog dance; the arrival sentence;
the `CLOUD` badge; a real `deca-2.6-mini` turn on the orb; the cloud agent
editing the handed-off tree and quoting the result; the user continuing in the
same transcript.

Not proven here: the follow-up turn's reply (capture ended while it ran); a
push from the cloud tree; reattaching after quitting and restarting the app;
and the absence of a return path beyond code inspection (the return command,
`star/return/<id>` publishing, side-worktree apply, snapshot download and the
return-only lease/state were removed in this branch).

## Reproduce

```sh
# 1. build the branch
go build -o /tmp/oneway/bin/star-core .

# 2. a laptop checkout at origin/main with unsaved work
git clone --depth 1 https://github.com/GenLabsAI/star /tmp/oneway/laptop
cd /tmp/oneway/laptop && git checkout --detach 1a7e0a21b

# 3. record the TUI
python3 artifacts/handoff-proof/oneway/record_oneway.py \
  --workdir /tmp/oneway/laptop --out /tmp/oneway/run
python3 artifacts/handoff-proof/oneway/render_stills.py \
  --frames /tmp/oneway/run/frames --out /tmp/oneway/run/stills \
  --font /path/to/DejaVuSansMono.ttf
```

`record_oneway.py` needs `pyte` and a `DECA_API_KEY` in the environment; it
sets `DECA_MODEL*`, `GITHUB_TOKEN` is read from the environment for the
handoff push.
