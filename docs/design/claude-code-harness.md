# Claude Code harness on star

Status: stage 1 (local) built and proven. Stage 2 (cloud) in progress.

This document describes how star runs a turn through the real Claude Code
harness, how the same harness is meant to run in the cloud, and what is
still missing. It is written in plain words.

## The idea

Star can use the Claude Code harness as its model-call loop, so star users
get Claude Code's real behaviour: its tools, its subagents, its hooks, its
memory files and its permission model. The interface stays star's own: the
Crush bubbletea terminal UI. The harness does not print to the terminal and
star does not build a second UI. The harness's events drive the UI that
already exists.

The same harness must work in two places:

1. On the user's own machine.
2. On a cloud machine, for a run that owns its turn and its code.

Both use the same star session, the same transcript and the same renderer.

## How it works locally

Star starts `@agentclientprotocol/claude-agent-acp` as a child process in
the project folder. That package (the ACP adapter) wraps the Claude Agent
SDK, which is Claude Code. It speaks the Agent Client Protocol (ACP) over
stdio as newline-delimited JSON-RPC.

The pieces in star:

- `internal/harness/client.go` — the ACP client. Starts the process, sends
  requests, answers the harness's requests, and reads its notifications.
- `internal/harness/run.go` — one turn: store the user message, start the
  harness, initialize, create or load a session, send the prompt, follow
  the updates until the turn ends or the user cancels.
- `internal/harness/translate.go` — turns ACP session updates into the same
  message-store writes the native agent makes: text, reasoning, tool calls,
  tool results, and one assistant message per step. The UI renders those
  writes through its normal pipeline, so a Claude Code turn looks like a
  star turn.
- `internal/workspace/app_workspace_harness.go` — the workspace hook the UI
  calls, with the same fire-and-forget and cancel behaviour as a native run.
- `internal/ui/model/harness.go` — the `/harness` mode for a session. It is
  also a command palette entry, "Claude Code Harness". The status bar shows
  a CLAUDE CODE badge while the mode is on.

Permission requests from Claude Code arrive as ACP
`session/request_permission`. Star answers them with its own permission
service, so the user sees star's Permission Required dialog with Allow,
Allow for Session and Deny, and the command or diff in view.

### Memory between turns

Each star session remembers the harness session it created. The first
turn creates a harness session and stores its id under the project's data
directory. Later turns ask the harness to load that session, so Claude Code
carries its own conversation forward. The transcript star draws comes from
the message store, so the two views agree.

### Credentials locally

The harness uses the user's own Claude Code sign-in, or `ANTHROPIC_API_KEY`
when it is set. Star passes its environment to the child process and adds
nothing. A missing credential shows up on the first prompt; star turns that
into a clear message that says to sign in with `claude` or set
`ANTHROPIC_API_KEY`.

Star does not yet run the harness on deca models. That decision is open.

## How it works in the cloud

A cloud turn runs the same harness, on the cloud machine, and streams its
ACP events back to the star UI over the existing relay. Star's cloud client
already speaks ACP over that relay, so the translation code above is the
only renderer.

### The worker contract

Star sends this field in the existing `acp_init` frame, next to the model
and repository fields it already sends:

```json
{"type": "acp_init", "harness": "claude-code", ...}
```

- The worker starts the Claude Code harness (through the ACP adapter) as
  the agent for that turn.
- The worker uses the Claude credential star sends in the same frame
  (`anthropic_api_key` or `claude_code_oauth_token`). If the harness is
  requested and no credential is present, the worker **fails loudly** with
  a clear reason and a turn error; it must not fall back to another agent.
- Any other `harness` value, or none, keeps today's behaviour: the sealed
  cloud bridge.
- No other subcommands or flags are added.

Star refuses to start a cloud harness turn when the local environment has
no Claude credential, so the user sees the problem before the turn.

### The worker as built

`acp_claude.py` in `GenLabsAI/opencode-action-harness`, dispatched by the
new `acp-session-claude.yml` with the same inputs, relay pairing, state
stash and timeout as `acp-session.yml`. It:

1. Waits for `acp_init` on the relay socket, which it owns as the runner.
2. Fails loudly if `acp_init.harness` is not `claude-code`, or if there is
   no `anthropic_api_key`, `claude_code_oauth_token` or matching env var.
   It sends the reason as a turn update and exits non-zero. It never starts
   another agent.
3. Checks out `repo_url`/`repo_branch`/`repo_commit` with `git_token`, runs
   the setup and resume scripts, then starts
   `@agentclientprotocol/claude-agent-acp@0.117.1` in that project with the
   Claude credential in its environment.
4. Passes ACP frames both ways: the harness's stdout lines to the relay,
   and the browser's requests to its stdin. Permission requests from the
   harness reach star as JSON-RPC requests, so the user sees the same
   Permission Required dialog as a local turn.

A `harness` value on the session-create call only chooses which workflow
starts, because the sealed bridge cannot choose an agent for itself. The
value in `acp_init` stays the authority the worker checks, so a turn that
lands on the wrong worker fails loudly instead of silently using a
different agent. A live runner is reused only for the same harness.

### Live

The worker and the route are on the default branch of both repos, and the
API is deployed. Measured on 2026-12-11:

- An unknown harness value is refused: `HTTP 400 {"error": "Unknown
  harness: bogus"}`.
- A turn with `"harness": "claude-code"` dispatches `acp-session-claude.yml`
  and runs on a real runner. Without a credential it ends with "The Claude
  Code harness needs a Claude credential on this cloud machine", as above.
- A normal turn, with no harness, still runs on the sealed bridge and
  answered "2 + 2 = 4." with `end_turn`.
- On one chat id, alternating Claude and normal turns never reused a runner
  of the other kind.

Proof: `artifacts/claude-code-harness/cloud/` and
`cloud-worker-local.txt`, `cloud-worker-no-credential.txt`.

## What is still missing

- Star's cloud mode is not built. It waits for a Claude credential, and the
  rule is that the backend goes live before star depends on it.
- The live cloud proof needs a Claude credential for the cloud machine
  (`ANTHROPIC_API_KEY` or a Claude Code login token). The worker and star
  both say so plainly when it is absent.
- The harness's subagent transcripts, to-do/plan updates and session
  titles are ignored. They do not break a turn, but star does not show
  them.
- Cancel is sent as `session/cancel`; it is not yet exercised in a proof.
- Deca model support for the harness is undecided.
- Only the `@agentclientprotocol/claude-agent-acp` version pinned in
  `internal/harness/command.go` is tested. `STAR_HARNESS_CMD` overrides it.
