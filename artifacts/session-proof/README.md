# Thread read-only proof

Star used to lock threads for reasons the owner never asked for. This
directory holds the proof for the rule that replaced them: **a thread is
read-only only when it was made on another computer.** A thread whose
working directory was deleted gets an empty directory back and carries on.

The model here is scripted (`stub_model.py`) because this machine has no
provider credentials. Star, its agent loop, its tools, its database and
its TUI are the real binary built from this branch. Every frame is the
real terminal, replayed from the recording beside it.

## What was locked before

| Cause | What the user saw |
| --- | --- |
| A thread written by an older version (before sessions recorded a machine and a directory) | Nothing locked it, but nothing could tell it apart from a foreign one either, so the app had no way to keep the owner's rule. |
| The thread's working directory was deleted | `Failed to change directory: chdir ...: no such file or directory`, exit 1. The thread and its work were unreachable (`frames/02-deleted-dir-old-version.txt`). |
| A thread from another computer | Nothing was listed at all: sessions live in the project's own `.crush` database, a session carried no machine name, and a shared project folder showed foreign threads as ordinary ones. |
| A different model, or a provider that is gone | Not locked: `sessionSelection` falls back to the selected default and logs `Not resuming a session on a model no longer offered`. Kept as is. |
| A missing worktree or path | Same as the deleted directory: the path is recreated now. |

## What the runs show

`bin/star-baseline` is Star built from the commit before this change, so
its thread database is the one an older version writes.

1. `frames/00-old-thread-before.txt` — the thread database made by the
   older binary has no `machine` or `working_dir` columns.
2. `frames/01-old-thread-turn.txt` — the new binary opens that thread from
   the sessions list and takes a real turn in it. `frames/01-old-thread-db.txt`
   shows the row after the migration: `machine` and `working_dir` empty, so
   the older thread counts as this machine's own and stays writable.
3. `frames/02-deleted-dir-old-version.txt` — the older binary refuses to
   start in the deleted directory (exit 1).
4. `frames/03-deleted-dir-recreated.txt` — the new binary recreates the
   directory empty and the thread takes a real turn in it.
   `frames/03-deleted-dir-listing.txt` shows the recreated directory.
5. `frames/05-sessions-list.txt` — a thread made under the hostname
   `other-laptop` is still listed, as `Thread proof · from other-laptop`.
   This still comes from the same run as
   `frames/06-foreign-read-only.cast`.
6. `frames/06-foreign-read-only.txt` — the same thread opens and reads, the
   sidebar says `read-only · from other-laptop`, and a prompt is refused
   with `This thread is from other-laptop. It is readable here, but it can
   only continue on other-laptop.`

`frames/07-model-requests.jsonl` is the model log: it shows the turns that
ran and that the refused prompt never reached the model.

Every `.cast` file beside a frame is the full asciinema recording of that
terminal at 150x42.

## Run it

```sh
go build -o bin/star ./main.go                 # this branch
git worktree add --detach .toolchain/baseline <old-commit>
(cd .toolchain/baseline && go build -o ../../bin/star-baseline ./main.go)
python3 -m venv .toolchain/py && .toolchain/py/bin/pip install pyte
bash artifacts/session-proof/run.sh
```

The script writes `frames/` fresh every time.

## What still is read-only, and why

Only a thread whose recorded machine is not this computer. It stays
listed, it opens, it reads, and it says which machine it came from. A
thread created before sessions recorded a machine is treated as this
machine's own, so old threads are writable.
