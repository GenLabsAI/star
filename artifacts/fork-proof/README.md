# Fork proof: a thread copied at a point

Still frames cut from a colour recording of the real Star binary. The model
is a scripted local OpenAI-compatible endpoint (`stub_model.py`): this
machine has no provider credentials, so a real model could not be driven
from here. Everything above the model — the fork command, the message copy,
the session store, the cloud/local flag, the session list and the TUI — is
production code built from this worktree.

## What changed for the user

`/fork` (the **Fork From...** command, or the **Fork** button on a message)
already copied a conversation in the terminal. This work keeps that and
fixes what the copy got wrong:

- A fork of a **cloud** conversation now keeps running on the cloud. Before,
  the copy quietly ran on the local machine. The toast says which one it is:
  `Forked conversation — the fork runs on the cloud like the original.`
- A fork of a **local** conversation stays local, with the plain
  `Forked conversation` message.

## The recordings

`cast.py` runs `bin/star` in a 170x45 pty (a 1700x1000 pixel window) with
`TERM=xterm-256color`, `COLORTERM=truecolor` and `CLICOLOR_FORCE=1`, and
writes every byte the TUI emits to an asciinema v2 cast. `render_cast.py`
refuses a cast that carries no SGR colour, replays it through a terminal
emulator, and paints the chosen screens with JetBrains Mono at 1734x999.

Two recordings, each a fresh process with a fresh workspace and its own
`HOME`:

| Cast | What it exercises |
| --- | --- |
| `frames/fork.cast` | Ask a question, fork from the newest message, take a different direction in the fork, then go back to the original. |
| `frames/cloud.cast` | Turn cloud mode on, fork, and check that the fork keeps the cloud badge. No cloud turn is run: this machine has no cloud credentials. |

## What the stills show

| Frame | What a person will notice |
| --- | --- |
| `frames/01-original-approach-a.png` | The original conversation "Checkout retries": one question, one answer, approach A. |
| `frames/02-fork-with-the-same-context.png` | Right after the fork: the sidebar title is **Fork of Checkout retries**, the same question and answer A are in the transcript, and the toast says `Forked conversation`. |
| `frames/03-fork-approach-b.png` | The fork asked for the other approach and got a different answer (approach B). The earlier turn is still above it. |
| `frames/04-both-sessions-listed.png` | The session list holds both: **Fork of Checkout retries** (4 seconds ago) and **Checkout retries** (16 seconds ago). |
| `frames/05-original-still-works.png` | Back in the original: it kept its own two turns, took a new prompt, and answered on approach A again. Nothing from the fork is here. |
| `frames/06-cloud-fork-says-cloud.png` | A fork of a cloud conversation says where it runs: `Forked conversation — the fork runs on the cloud like the original.` |
| `frames/07-cloud-fork-keeps-the-badge.png` | The same fork, loaded: the **CLOUD** badge is still in the status bar and the earlier turn was copied. |

## How to check it rather than believe it

`stub-requests.jsonl` has one line per model request. The line for
`fork-answer` says `carried_question: true` and `carried_answer_a: true`:
the fork's request to the model really did include the question and the
answer from the original, and not just what the screen shows.

## The desktop call and `star run --fork`

`acp_fork.py` drives the real `star acp` server over stdio the way Star
Desktop does, and then runs `star run --fork`. Its log is `acp-fork.json`:

- `initialize` advertises `sessionCapabilities: {"fork": {}}`;
- `session/fork` answers with a new session id;
- `session/load` of the copy replays the same question and answer, and
  `session/load` of the source shows the source unchanged;
- `star run --fork <id> "..."` answers approach B in the copy and prints
  `forked session <id>`;
- the session list then holds `Fork of Checkout retries` twice and
  `Checkout retries` once.

The Go ACP library in `go.mod` (v0.6.3) has no fork method, so the call is
answered by `internal/acp/fork_bridge.go`. This run is the check that the
bridge answers it on the real binary.

## Speed

`Session.Fork` copies rows in one SQLite transaction. Measured on this
machine with `go test ./internal/session`:

| Messages in the source | Fork takes |
| --- | --- |
| 200 | 23 ms |
| 1,000 | 129 ms |
| 4,000 | 434 ms |

A long session (a few hundred turns to a few thousand messages) forks in
well under a second.

## Run it

```sh
PROOF_PYTHON=.prooftools/pyenv/bin/python \
PROOF_FONTS=.prooftools/fonts \
bash artifacts/fork-proof/record.sh
```

It builds `bin/star`, starts the stub model, records both casts and cuts
the stills. `PROOF_PYTHON` needs `pyte` and `pillow`; `PROOF_FONTS` needs
`JetBrainsMono-Regular.ttf` and `JetBrainsMono-Bold.ttf`.
