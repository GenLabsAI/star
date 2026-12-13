# Forking a conversation (patch 0019)

One description, one implementation: `internal/fork`. The terminal's Fork
button and Fork From... menu, `star run --fork`, and Star Desktop's Fork
action (through the ACP `session/fork` call) all call it, so they copy the
same history and refuse in the same words.

Star Desktop is the pinned Paseo app (`6d9c2f71`, v0.20.2) plus the patches in
`patches/`. Upstream's **Fork** action copies a *summary* of the chat into a new
draft; `0019-exact-fork.patch` makes it copy the conversation exactly for
providers that can do it, Star itself included.

## What a fork does

- It makes a new conversation from an existing one.
- The new conversation has the same history as the original, up to and
  including one message: the fork point. With no named point, the fork stops
  at the end of the last turn, which is the newest user or assistant message.
- The copy continues on its own, on this machine.
- The original is not touched.

A conversation that ran on the cloud forks the same way: the copy holds the
same history and its later turns run here. A cloud turn belongs to one remote
run and a copy cannot join it, so no platform keeps cloud mode on a copy and
none refuses a cloud conversation either.

## Where the entry points meet

| Entry point | Path |
| --- | --- |
| Terminal: Fork button, `/fork`, Fork From... | `UI.forkSession` → `Workspace.ForkSession` → `fork.Thread` |
| `star run --fork <session> "<prompt>"` | `forkSessionInWorkspace` → the same workspace method, or `forkSessionWithClient` → `POST /workspaces/{ws}/sessions/{id}/fork` → `Backend.ForkSession` → `fork.Thread` |
| Star Desktop: Fork in new tab | `use-fork-agent.ts` → `agent.fork_exact.request` → `session/fork` → `Agent.ForkSession` → `fork.Thread`, then `importProviderSession` (`session/load`) replays the copy into the new tab |

`star run --fork` and Star Desktop name no fork point, so both fork at the end
of the last turn. A named point comes only from the terminal's Fork button or
Fork From... list, and the list offers exactly the messages the shared fork
accepts (`fork.IsPoint`).

## Refusals

Each refusal is one sentence, written in `internal/fork` and used by every
entry point:

| Case | Sentence |
| --- | --- |
| still running | Cannot fork this conversation while it is running. Wait for it to finish, then try again. |
| no longer exists | Conversation "<id>" was not found. |
| no history | Cannot fork this conversation: it has no messages to fork at yet. |
| not a fork point | Cannot fork from that message: it is not a message of this conversation. |

The daemon answers a refusal with 404 / 409 / 422 and the same sentence in the
body. The ACP bridge answers a refusal with `-32602` and the same sentence, so
Star Desktop shows what the terminal shows.

## Still different

- **Fork in new workspace** in Star Desktop is still the summarised draft. The
  copy has to live in the new checkout, and this patch does not import a fork
  into a newly provisioned workspace. Only **Fork in new tab** is exact.
- Providers that cannot fork (Claude, Codex without a fork call, and so on)
  keep the summarised draft. The daemon answers `unsupported` and the app
  falls back.
- Only the terminal tracks cloud mode, so only the terminal's report can say
  that a copy of a cloud conversation runs on this machine. The copy itself
  is the same on every platform.

## What was checked

- `internal/fork` table tests: every refusal sentence, the default point, a
  named point, and a refusal that never copies.
- `internal/acp` tests: the bridge answers `session/fork`, refuses with the
  shared sentence at `-32602`, and copies a real conversation up to the last
  turn.
- `internal/ui/model` tests: the Fork button and the dialog fork, also for a
  cloud conversation, which makes the same local copy.
- `star run --fork` and `star acp` were run against the real binary and a
  local fake provider; `artifacts/fork-proof/` holds the transcripts.
- The Star Desktop app itself was **not** built or run: this machine has no
  display server (no Xvfb) and no Electron build of the Paseo tree. The
  Desktop path is covered by the `star acp` transcript (the real `session/fork`
  and `session/load` calls the app makes) and by the `internal/acp` tests.

## Apply

```sh
git clone https://github.com/getpaseo/paseo.git paseo
cd paseo
git checkout 6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6
for p in ../star/patches/00*.patch; do git apply "$p"; done
```
