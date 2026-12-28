# TUI + Watchtower proof pass

Date: 2026-12-28

## 1. Branch and commit

- Target branch: `fix/star-web-fixes` at `5bd534064cccf7e9f7304a531f36153f25b08578`.
- Git refused to check out `fix/star-web-fixes` here because another chat
  worktree (`/workspace/chats/bc86fa1593c8b4f31f30690d`) already has that
  branch checked out.
- This worktree is therefore on detached `HEAD` at
  `5bd534064cccf7e9f7304a531f36153f25b08578`. The commits below are on that
  detached HEAD. Nothing was pushed, merged, tagged, or released.

## 2. Build

- Installed Go 1.27.5 (from go.mod) from go.dev in `$HOME/toolchains/go`.
- Built the Go core the way the README and Taskfile do it:

  ```sh
  CGO_ENABLED=0 GOEXPERIMENT=greenteagc go build -o bin/star-core .
  ```

- `./bin/star-core --version` printed: `star version devel` (no ldflags were
  used; release builds set the version with `-ldflags`).
- Built the Rust launcher with `cd launcher && cargo build --release`; it
  produced a 1.7 MB `star`. It was not used for the TUI screenshots (the TUI
  ran `star-core` directly). Running `star --version` started the launcher's
  first-run update download; it was stopped and no `~/bin` files were left.

## 3. `star watchtower --json --watch` (real runs)

Evidence files in this folder:

- `watchtower-signed-out-crash-before-fix.txt`
- `watchtower-signed-out-after-fix.jsonl`
- `watchtower-signed-in-shape.txt`
- `watchtower-signed-in-snapshot.redacted.json` (prompts/events redacted)
- `watchtower-signed-in-refresh-timeline.txt`

### Signed out

Before the fix, the command panicked before printing any JSON:

```
panic: runtime error: invalid memory address or nil pointer dereference
  github.com/charmbracelet/crush/internal/threads.(*Client).allowedWithRunToken
  ... internal/threads/api.go:322
  github.com/charmbracelet/crush/internal/watchtower.(*Service).listThreads
```

Exit code was 2. Cause: `AccountFromEnv()` returned a typed nil
`*threads.Client`, which became a non-nil `watchtower.Account` interface.

After the fix, `--json --watch` printed one JSON line every 2 seconds:

```json
{"signed_in":false,"machine":"myy4svi8lm","at":"...","unread_count":0,"account_err":"","sessions":[]}
```

5 lines in 9 seconds, timestamps exactly 2 s apart. One-shot
`star watchtower --json` exits 0. Plain `star watchtower` prints:
`Nothing is running right now. This machine only; sign in to see cloud agents too.`

### Signed in

No saved `deca-session.json` exists on this machine. The real signed-in run
used the `DECA_API_KEY` already present in the environment against
`https://api.genlabs.dev` (no secret was printed or written to files).

- Top-level fields: `account_err`, `at`, `machine`, `sessions`,
  `signed_in`, `unread_count`.
- Session fields: `access`, `attached`, `ended_at`, `failure_reason`,
  `helpers`, `hub_question`, `id`, `last_activity`, `live`,
  `local_session_id`, `machine`, `model`, `project`, `prompt`, `question`,
  `queued`, `recent`, `run_id`, `seen`, `source`, `started_at`, `state`,
  `steering_supported`, `thread_id`, `title`.
- First snapshot: `signed_in:true`, `account_err:""`, `unread_count:0`,
  112 sessions (52 done, 14 failed, 8 starting, 38 stopped).
- Does it update? Yes. The loop sleeps 2 s, but with 112 threads a real
  refresh took about 23 s for the first snapshot and about 6 s between the
  next two snapshot timestamps (`10:04:25.5` -> `10:04:51.0`). A 32 s run
  produced 2 snapshots.
- How it stops: SIGINT stops it cleanly with exit code 130 and no stack.
  Output is one JSON object per line (newline-delimited JSON), not a JSON
  array.

## 4. TUI (real binary, tmux 120x36)

`bin/star-core` ran in tmux at `120x36` with `TERM=xterm-256color`,
`COLORTERM=truecolor`. Screenshots are tmux `capture-pane -e` captures
rendered with `render_ansi.py` (pyte + Pillow, Fira Mono). Text frames are
saved beside each PNG.

- `screens/01-first-run-welcome.png` — fresh HOME, signed out:
  "To start, let's choose a provider and model." with the provider/model
  picker.
- `screens/02-session-list-live.png` — `ctrl+s` session list, signed in.
- `screens/03-command-palette.png` — `ctrl+p` command palette.
- `screens/04-search-dialog.png`, `screens/04b-search-results.png` — Search
  dialog and query `migration` returning 3 real indexed matches.
- `screens/05-chat-reply.png` — chat view with a real reply.
- `screens/06-session-list-stub-teams-hidden.png` and
  `screens/07-session-list-stub-teams-shown.png` — team rows toggle.
- `screens/08-local-readonly-open.png` and
  `screens/09-live-local-readonly-open.png` — opening read-only rows.

Model path: no LLM provider key with credits is available here. The chat
reply used the repo's local scripted OpenAI-compatible model
(`artifacts/tui-modes/stub_model.py`, configured in `crush.json`). The real
agent loop, tools, and TUI ran; only the model endpoint was local. The
GenLabs account API was the live API for the signed-in session list.

## 5. Session list behaviour

- Live API (`DECA_API_KEY`, real `api.genlabs.dev`): 10 `[this device]`
  local sessions (seeded through `tools/searchproof`), 2 `[cloud]` live
  account threads, and 2 `[local, read-only]` live account rows (`helper
  probe`, `(untitled local thread)`) in one list.
- Team rows: the live account has no teams (`star teams list` ->
  `No teams yet`), so `ctrl+t` showed no change on live.
- Team half on the local account stub (`artifacts/session-list/serve_stub.py`
  via `DECA_AGENT_API_BASE_URL`; real binary, local store, and TUI): default
  list hides team rows (10 `[this device]`, 1 `[cloud]`, 1 `[local,
  read-only]`). After `ctrl+t`, 2 `[team Alpha]` rows appear (`Team cloud
  plan`, `Team local run`); the private team note stays hidden.
- A local thread on another device is marked `[local, read-only]` in both
  live and stub lists.
- Opening the live `[local, read-only] helper probe` row showed its
  transcript and prompt box. No read-only notice appeared at open; the
  read-only notice code triggers only when the hub reports a local run or a
  403. The stub lacks the hub state route, so it shows the stub's 404 line.

## 6. Rendering glitches seen

- The welcome/header wordmark shows the box-drawing STAR with slash rows
  around `devel`. The A/R glyphs look like boxes/tables at 120x36. This is
  the known example from earlier passes. It comes from commit `53b019655`
  ("replace TUI wordmark with the Star box-drawing logo") and
  `internal/ui/logo/logo_test.go` pins the exact string, so it was not
  changed.
- The Search dialog `Search unavailable: search failed: search titles: sql:
  database is closed` error did **not** reproduce. Search returned results.
- No other crash or broken key hint was seen. The session-list footer hint
  truncates with `…` at 120 columns, which is normal.

## 7. Fix made

- `internal/watchtower/watchtower.go`: `AccountFromEnv()` now returns the
  `Account` interface instead of `*threads.Client`, so signed out it returns
  a real nil interface. This fixes the panic in `star watchtower` and in the
  TUI Watchtower dialog.
- Commit: see `git log` on this detached HEAD (`fix(watchtower): avoid nil
  client panic when signed out`).

Checks run after the fix:

- `go build ./...` — pass
- `go vet ./...` — pass
- `GOOS=windows go build ./...` — pass
- `go test ./internal/watchtower` — pass

## 8. What a fully real signed-in run still needs

- An LLM provider API key with credits for a real model reply (only the
  GenLabs account key `DECA_API_KEY` was available).
- A stored `star login` session file (none on this machine; env key worked).
- An account with at least one team to see team rows from live data (the
  live account has none; the team rows proof used the local stub).
- The commits are on detached HEAD because `fix/star-web-fixes` is checked
  out in another chat worktree. They need to be applied/merged onto that
  branch by you or by the worktree that holds it.
