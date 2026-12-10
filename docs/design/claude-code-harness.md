# Replacing Star's agent runtime with Claude Code

**Question.** Can Star stop running its own model loop and let Claude Code run
it instead, by starting `claude -p --output-format stream-json` behind an ACP
adapter?

**Short answer.** Yes for the display, no for a drop-in replacement.

- Star's TUI already draws a real turn from the real adapter. The spike on
  `proof/claude-harness-spike` shows it.
- The model loop is the easy part. The hard parts are the things Star does
  around the loop: its own tools, its approval rules, its transcript records
  and its cloud handoff.
- Three of the four model paths are possible. A Claude subscription is
  possible in code but needs Anthropic's permission in business terms.
- Do it in one place first: the cloud runner. Keep the local agent loop.

Words used below:

- **Harness**: the program that calls the model in a loop and runs its tools.
  Today that is Star's own code. In this plan it is Claude Code.
- **Adapter**: a small program that turns the harness's events into ACP
  frames. Here it is `@agentclientprotocol/claude-agent-acp`.
- **ACP**: Agent Client Protocol. A JSON-RPC protocol over stdio, or over a
  socket, that says "the agent said this", "call this tool", "may I?".
- **TUI**: the text interface in this repository.

---

## 1. What Star's agent runtime is today

Read from this branch. Nothing here is estimated.

### Where the model is called

The loop lives in `internal/agent`:

| File | Lines | Job |
| --- | --- | --- |
| `internal/agent/coordinator.go` | 2,667 | Owns named agents, builds the tool list, dispatches a run. |
| `internal/agent/agent.go` | 2,990 | One session's agent: builds the request, streams the answer, runs tool calls, writes messages. |
| `internal/agent/tools/*.go` | 10,667 (53 files, 39 tool constructors) | Every built-in tool. |
| `internal/agent/templates/*` | 768 | The system prompts. |

The model itself comes from `charm.land/fantasy`, a library that speaks
Anthropic, OpenAI, Gemini and others. Star calls it in six places:

- `internal/agent/agent.go:1777` — the first turn of a run.
- `internal/agent/agent.go:2339` — each later step of the same run.
- `internal/agent/request_guard.go:124`, `refusal_retry.go:54`,
  `hyper_credits.go:57` — wrappers around those two calls (timeouts, retry on
  refusal, credit handling).
- `internal/memory/extract.go:466` — one small call after a turn, to save
  remembered facts.

The two calls in `agent.go` are the loop. Each one streams text, thinking and
tool calls. When a tool call arrives, `agent.go` runs it and sends the result
back into the next model call.

### Where tool calls happen

Tools are `fantasy.AgentTool` values built in `coordinator.buildTools`
(`internal/agent/coordinator.go:1202`) and run inside this process:

`bash`, `edit`, `multiedit`, `write`, `view`, `ls`, `grep`, `glob`, `fetch`,
`download`, `agentic_fetch`, `todos`, `job_output`, `job_kill`, `job_list`,
`monitor`, `memory`, `schedule_wakeup`, `team`, `search_history`,
`question`, `enter_worktree`, `exit_worktree`, seven LSP tools, two MCP
resource tools, the `agent` subagent tool, plus user tools from config and
MCP servers.

Before a tool runs, `internal/permission` asks the user. Before that,
`internal/hooks` may run a shell command. Both are outside the model loop, so
they are the parts most affected by this plan.

### Where the transcript lives

- `internal/message` is the in-memory model of a message (text, thinking,
  tool call, tool result, finish marker).
- `internal/session` and `internal/db` write those messages to SQLite.
- Components subscribe to `internal/pubsub`, so the TUI redraws when a message
  changes.

The database is the record. The TUI is only a view of it.

### How much code would move out

If the loop moved out, these would go:

- `internal/agent/agent.go` and `coordinator.go`: 5,657 lines.
- `internal/agent/tools`: 10,667 lines in 53 files.
- `internal/agent/templates`: 768 lines.
- Most of `internal/permission`: 2,034 lines, which exists to approve Star's
  own tool calls.

That is about 17,000 to 19,000 lines and roughly 30 tool registrations. Six
model call sites disappear.

These would stay: the message and session stores, the TUI, the cloud client,
MCP client code, hooks, and the config.

---

## 2. How Star speaks ACP today, and to what

Star has two separate ACP parts. They point in opposite directions.

**Star as an ACP agent (server).** `internal/acp` (2,011 lines) makes Star
itself an ACP agent over stdio. `star acp` starts it. Paseo, the desktop and
web UI, drives Star that way. This part has nothing to do with running a
harness: it is Star offering itself to someone else.

**Star as an ACP client.** `internal/cloud` is the client:

- `CreateACPSession` (`internal/cloud/client.go:289`) posts to
  `/deca/v1/cloud/acp/session` and gets a websocket URL.
- `relayTurn` (`internal/cloud/runner.go:323`) speaks JSON-RPC over that
  socket: `initialize`, `session/new`, `session/prompt`, then streams
  `session/update`.
- The socket carries a one-byte frame prefix: `0x00` data, `0x02` exit,
  `0x03` ping. Frames carry a sequence number so a dropped connection can
  resume where it stopped (`internal/cloud/stream.go`).
- `cloudTurn.apply` (`internal/cloud/runner.go:750`) turns ACP updates into
  message-store writes: assistant text, reasoning, tool calls, tool results,
  finish markers.

This is the important part: **the TUI does not speak ACP**. It reads Star's
message store. The cloud client translates ACP into that store, and then the
TUI draws it like any local turn. So "Star already knows how to display ACP"
is true only through `cloudTurn.apply`.

### Which ACP update kinds Star renders

`cloudTurn.apply` handles exactly four:

| ACP update | What Star does with it |
| --- | --- |
| `agent_message_chunk` | Appends text. If the chunk holds an image, saves it and links it. |
| `agent_thought_chunk` | Appends reasoning text. |
| `tool_call` | Adds an unfinished tool-call part. |
| `tool_call_update` | Finishes the call, writes a tool message, closes the step. |

Everything else is ignored: `plan`, `session/request_permission`,
`available_commands_update`, `usage_update`, `session_info_update`, terminal
updates, subagent updates. The spike saw all of those on the wire and the TUI
showed only the four.

Two smaller facts from the code, both visible in the spike:

- The tool row title comes from `_meta.starToolName`, then from the ACP
  `title`, then from `"bash"`. The adapter puts its tool name in
  `_meta.claudeCode.toolName` and sends the title `Terminal` for Bash. So
  Star shows a row called `Terminal`, not `bash`.
- Star's cloud client never answers `session/request_permission`. A cloud
  bridge must answer it, or the turn waits. The spike's relay answered it.

---

## 3. The adapter

Package: `@agentclientprotocol/claude-agent-acp`. Version used here: `0.116.0`.
The older names `@zed-industries/claude-code-acp` and
`@zed-industries/claude-agent-acp` are deprecated on npm.

It needs Node 22 or newer. It ships the Claude Code program (`claude`
2.1.337) inside the package, so nothing else must be installed.
`CLAUDE_CODE_EXECUTABLE` points it at a different `claude` binary. That is the
one setting to remember: it is how Star chooses which Claude Code build runs.

### What it maps

From its README, and confirmed in the frame dump from this spike:

- **Tool calls**: `tool_call` then `tool_call_update` frames, with a kind
  (`execute`, `edit`, `read`, …), a title, raw input, raw output and text
  content. Confirmed: a Claude Code `Bash` call arrived as `tool_call`
  (`title: "Terminal"`, `kind: "execute"`) and three `tool_call_update`
  frames.
- **Permission prompts**: `session/request_permission` with
  `allow_once`, `allow_always`, `reject_once` options. This is the real gate.
- **Edit review**: edit tool calls carry a `diff` content block, and the
  adapter also offers a git-patch extension.
- **Images**: content blocks in messages and tool results.
- **TODO lists**: `plan` updates from Claude Code's todo tool.
- **Terminals**: interactive and background terminals, as ACP terminal
  requests to the client.
- **Slash commands**: `available_commands_update`. Confirmed: 41 commands
  from Claude Code and its plugins.
- **Subagents**: nested transcripts as their own sessions.
- **MCP servers**: passed in `session/new`, including servers the client
  serves over ACP itself.
- **Resume/load**: `session/load` replays a saved session.
- **Other**: `usage_update` with a cost, `session_info_update`,
  config options (the permission mode and the model are two of them).

### What it does not do

- It does not know Star's tools. Memory, monitor, team, todos, worktrees and
  the LSP tools are not there. Claude Code has its own equivalents for some
  (TodoWrite, Task) but not for others (memory notes, wake-ups, LSP rename).
- It does not answer its own permission prompts. Someone must.
- It does not keep Star's transcript. It keeps Claude Code's own session
  files.
- It does not report every context compaction as an event.

---

## 4. What Star loses or must re-home

This is the part that decides the plan.

| Star feature | What happens under the adapter | Verdict |
| --- | --- | --- |
| `memory` tool (`.crush/knowledge`) | Not mapped. Claude Code has `CLAUDE.md` and skills, but not Star's note store or its post-turn extraction call. | **Star does it above the harness**: pass the notes as a skill or MCP server, or accept `CLAUDE.md`. The extraction step (`internal/memory/extract.go`) would have to run outside the harness. |
| `monitor` tool and wake-ups | Not mapped. Wake-ups are Star's scheduler, not a tool the harness owns. | **Star keeps it above the harness.** The model cannot call it unless it is an MCP tool. |
| Browser tool and previews | Not on `main`. They exist on `feat/cloud-browser-tool` and `feat/cloud-previews`. | **Gone** for a harness turn, unless rebuilt as an MCP server. |
| Approval UI (`internal/permission`) | The adapter sends `session/request_permission`; Star's cloud client drops it. | **Star must build it above the harness.** The TUI needs a permission dialog for cloud turns. Until then the bridge must answer, and that is a policy hole. |
| Cost and turn caps | Star has no spend cap and no step cap today. Only request timeouts (`internal/agent/request_guard.go`). Claude Code has its own limits but reports them as `usage_update`, not as a cap Star can enforce. | **Nothing to lose, nothing to gain.** If you want a cap, build it above the harness on `usage_update`. |
| `/cloud` handoff | The harness *is* the cloud runner. There is nothing to hand off to. | **Gone by design.** This is a simplification, not a loss. |
| Thread and run records (#52) | No such records exist in this repository today. Today's cloud transcripts are Star's own messages, written by `cloudTurn`. | **Must be re-homed in genlabsapi**: it has to store the ACP stream it already relays. Star cannot rebuild a run record from Claude Code's session files. |
| "No silent trimming" | Star's guarantee is its own relay: a lost frame is shown as `[cloud stream reconnected; N earlier frame(s) were not retained]` (`runner.go:616`). Claude Code compacts its own context and the adapter logs it (`[idle-compaction] skip…` in the spike). | **Gone unless Star adds it**: a note when the harness compacts, which the adapter does not currently publish as an event. |

The honest summary: the adapter covers the *model loop* well. It does not
cover Star's product. Star's tools, approval, records and memory all become
work above the harness — the same work, in a new place.

---

## 5. Models

The adapter passes the environment straight to Claude Code, so the model
choice is a Claude Code question, not an adapter question.

### The four combinations

| Path | What it needs | Verdict |
| --- | --- | --- |
| Anthropic Messages API key | `ANTHROPIC_API_KEY` | **Easy.** This is the supported path. |
| Anthropic-compatible gateway (litellm), strong tool-calling model | `ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN`, a model alias | **Easy to medium.** Works; behaviour changes and needs tuning. |
| OpenAI-compatible provider through litellm | The same as above, plus a model with reliable native tool calling | **Hard.** Works only as well as the translation. |
| Claude subscription (Pro/Max) | A logged-in `claude`, and the adapter started *without* `--hide-claude-auth` | **Not possible today.** Needs Anthropic's approval. |

### What a litellm proxy in front of Claude Code needs

- **Endpoint shape**: Claude Code speaks the Anthropic Messages API:
  `POST /v1/messages`, streaming with server-sent events, plus
  `/v1/messages/count_tokens` (optional) and `/v1/models` for the model
  picker. LiteLLM serves this shape at `/v1/messages`.
- **Model name mapping**: Claude Code sends Claude model ids (`claude-opus-…`)
  or whatever `ANTHROPIC_MODEL` / the settings file says. LiteLLM must map
  that alias to the real upstream model, and `/v1/models` should list it so
  the picker is not empty.
- **Headers**: `anthropic-beta` and thinking fields must pass through
  unchanged, or Claude Code gets a 400. A gateway that rewrites the body but
  drops the header breaks turns.
- **No native tool calling**: this is the real limit. Claude Code is a tool
  loop: every step is a `tool_use` block and a `tool_result` block. If the
  model cannot call tools, the loop answers once and stops, or the proxy
  invents calls. Either way Star would draw a turn with no work in it.

### What the spike showed about gateways

The spike ran the real adapter against a local scripted Anthropic endpoint.
Claude Code noticed it was not talking to Anthropic and printed a warning
into the transcript:

> "…your requests go through 127.0.0.1:8791, which isn't compatible with this
> update. Auto mode works for now…"

So the gateway path works, but Claude Code degrades some features on purpose
when the endpoint is not its own. That is a product risk, not a bug.

### The subscription path

The adapter refuses claude.ai subscriptions only when it is started with
`--hide-claude-auth`; without the flag it accepts a logged-in `claude`. So
the code path exists. The blocker is policy: Anthropic's Agent SDK terms say
third-party products may not offer claude.ai login or rate limits without
approval. Treat this as "ask Anthropic first, then build".

---

## 6. Host and cloud

### What Star already has

`internal/cloud` already runs an ACP agent on a GitHub Actions runner:

1. `CreateACPSession` asks genlabsapi for a session; genlabsapi dispatches
   the runner workflow.
2. The runner pairs with a websocket relay: `/relay/runner/<id>` and
   `/relay/browser/<id>`.
3. Frames travel with a one-byte prefix (`0x00` data, `0x02` exit, `0x03`
   ping) and a sequence number, so a viewer can reattach.
4. Star's TUI is the viewer. It writes the frames into the message store.

The runner side is a bridge script that today starts the model loop itself.

### What must be added

- A runner image with Node 22 and the adapter (or the adapter's standalone
  binary), plus `CLAUDE_CODE_EXECUTABLE` if a specific `claude` build is
  wanted.
- A bridge that only pumps stdin/stdout of the adapter to the websocket. That
  is much less code than the current bridge: no model loop, no tool loop.
- A permission policy. Someone must answer `session/request_permission`.
  Either the TUI, or a runner-side allow-list. Today the relay is a black
  hole for that request.
- Secrets: `ANTHROPIC_API_KEY` or gateway token on the runner, never in the
  repo.
- Records: genlabsapi must keep the ACP stream it relays, because the run
  record (#52) cannot be rebuilt later.

Nothing in the TUI must change for any of this. The spike proves that: it ran
the stock TUI against a local stand-in for genlabsapi.

---

## 7. Recommendation

**Do it, in one place first: the cloud runner.**

Reasons:

- The cloud path is already ACP-shaped. The TUI already draws cloud turns
  from ACP frames, so the display work is nearly done.
- The cloud runner is the part you replace wholesale. The local agent loop
  keeps working, so a bad turn costs one experiment, not the product.
- A local-first switch would change the most-used path first and the riskiest
  part (permissions) would still be unsolved.

Do not start with the local agent. Do not try to make one switch serve both.

### The four biggest risks

1. **Silent feature loss.** Star renders four ACP kinds. Plans, permissions,
   commands, usage and terminals arrive and vanish. Users would not see a
   missing feature, they would see odd behaviour.
2. **A hole where approval was.** The harness runs tools itself. If the relay
   auto-approves, Star's permission model is gone and nobody notices until a
   bad edit lands.
3. **Model compatibility.** A Claude model works. An OpenAI-compatible model
   behind litellm works only if tool calling survives the translation, and
   Claude Code changes behaviour on non-Anthropic gateways.
4. **No record and no cap.** There is no run record and no spend cap today.
   Moving the loop out makes both harder, because the transcript now lives in
   Claude Code, not in Star's database.

### The smallest version that proves the idea

The spike in `artifacts/claude-harness-spike/` is that version:

- the real adapter, started as a process;
- Star's existing ACP client and TUI, unchanged;
- a small local stand-in for genlabsapi;
- a scripted model, so no credential is needed.

It proves the display path. It does not prove a real model, a real runner, or
permissions. Those are the next three steps, in that order.

---

## 8. The spike: what ran, what it showed

Run on this machine, on this branch:

1. `@agentclientprotocol/claude-agent-acp` `0.116.0`, started by Node.
2. It started the `claude` binary shipped inside the package
   (Claude Code 2.1.337).
3. Claude Code was pointed at a local scripted Anthropic endpoint, because
   this machine has no Anthropic credential. **The model was stubbed.**
4. A local relay served `POST /deca/v1/cloud/acp/session` and the
   `/relay/browser/<id>` websocket, and pumped frames between the adapter
   and Star.
5. The real `star` binary, built from this worktree, ran in a 170x45 pty
   (1700x1000) with colour. `/cloud` was typed, then one prompt.

The TUI drew: the prompt, the agent's text, a live tool row, the finished
tool row, the answer, the turn footer and the CLOUD badge. Every tool call was
run by Claude Code, not by Star.

### What it proved

- The real adapter speaks ACP well enough for Star's current client.
- Star's TUI draws a real harness turn with no UI change.
- The frame kinds on the wire match what the code expects, and the other
  kinds are dropped exactly as the code says.
- The model can be a gateway, and Claude Code will say so in the transcript.

### What it did not prove

- A real model. The model was a script of two responses.
- A real runner or a real genlabsapi. The relay is local and 200 lines long.
- Permission handling. Claude Code auto-approved the one command; the relay
  would have auto-approved a prompt.
- Images, edits, diffs, plans, subagents, resume. The frame kinds are
  documented and were partly observed, but not rendered by Star.
- Cost, latency, or model quality.

Frames and scripts: `artifacts/claude-harness-spike/`.

---

## 9. The decision to make before real work starts

Choose where the harness runs first:

- **Cloud only** (recommended). The TUI stays as it is, the local loop stays
  as it is, and one runner changes.
- **Local first.** Faster to demo, but it forces the permission and tools
  questions immediately, because local turns run on the user's machine.
- **Both at once.** Not recommended. Two migrations share one risk budget.

The second decision, which can wait: who owns the approval prompt — Star's
TUI or the runner's allow-list.
