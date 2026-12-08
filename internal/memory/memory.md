# Memory

Durable notes about this repository and this user that outlive the session. Anything you store here is shown to your future self at the start of every session in this project, so a note must earn its space.

## Actions

- `save`: store a note. `name` is a lowercase slug (`ci-quirk`, `db-port`). `body` is markdown, written for someone who has none of today's context: say what is true, where, and why. A name that already exists is refused unless you pass `replace`; read the existing note first and only supersede it when it is now wrong or thinner.
- `search`: find notes by words. Use it before you save and whenever a task touches something this project may have surprised someone with before.
- `get`: read one note in full by name.
- `list`: show every note's name and first line.
- `forget`: delete a note that is no longer true.

`scope` is `repo` (default: this repository) or `global` (this user, every repository). Put build and test commands, layout quirks, and traps in `repo`. Put cross-project preferences ("uses `gh` not the web UI", "prefers table tests") in `global`.

## What to save

Save a note only when all three hold:

1. It is still true next week. A branch name, a failing test, a half-finished refactor is not memory.
2. It is not obvious from reading the code or the docs. `go build ./...` from the Makefile is not memory; "`go test ./...` freezes this 8 GB machine, run one package at a time" is.
3. It changes what you do next time: a command with a required flag, a convention with an exception, a service that must be started first, a decision and the reason it was made.

Good notes: how to build, test and lint this repo when it is not obvious; environment traps; architecture that spans files; a rejected approach and why it was rejected; what "done" means here.

Do not save: what you did this session ("fixed the parser"), todo lists, restated file contents, secrets, anything you have not verified, or a second copy of a note that already exists. If a note exists and is mostly right, update it instead of adding another.

A save that contains a credential is refused and nothing is stored. Record where the credential lives instead ("the staging deploy key is in 1Password"), never the value.

One note is one fact. Prefer `db-port` ("local Postgres listens on 5433 because 5432 is taken") over `database-notes` holding five unrelated lines.
