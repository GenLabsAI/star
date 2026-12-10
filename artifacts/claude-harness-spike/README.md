# Claude Code harness spike: Star draws a real adapter turn

`claude-harness-spike.gif` (in this folder) and `frames/*.png` are a recording of the real Star
TUI drawing one turn from the real adapter,
`@agentclientprotocol/claude-agent-acp` 0.116.0. Three frames, about eighteen
seconds, 170x45 cells (1700x1000) with truecolour.

The model is a scripted local Anthropic-compatible endpoint
(`stub_anthropic.py`). **The model was stubbed.** This machine has no
Anthropic credential. Everything above the model is production code: the
adapter is the published package, the `claude` binary is the one it ships
(Claude Code 2.1.337), the TUI is `bin/star` built from this worktree, and
Star's cloud client is untouched.

## What each frame is

| Frame | Caption |
| --- | --- |
| `01-cloud-mode-on` | Cloud mode on: the CLOUD badge is set, nothing sent yet. |
| `02-tool-call-from-harness` | The harness runs a Bash tool; Star draws the row while it runs. |
| `03-turn-answered` | The turn from the real adapter: tool result, answer, footer. |

Two details are worth reading in frame 3.

- The tool row says `Terminal`. That is the adapter's `title` for Claude
  Code's Bash tool. Star's `toolCallName` looks for `_meta.starToolName`,
  which the adapter does not send, so the row keeps the title.
- The block starting "Warning: We're changing auto mode…" is Claude Code's
  own notice about a non-Anthropic endpoint. The adapter passed it through as
  agent text, and Star drew it as agent text.

## The path

```
star (TUI, cloud mode)
  |  POST /deca/v1/cloud/acp/session  -> session id + websocket URL
  |  websocket, 0x00-prefixed JSON-RPC
local_acp_relay.py
  |  stdin/stdout JSON-RPC
claude-agent-acp (Node, real package)
  |  stdin/stdout, stream-json
claude 2.1.337 (ships inside the package)
  |  POST /v1/messages
stub_anthropic.py (scripted model)
```

Star's cloud client is the ACP client. The relay only moves frames and
answers the adapter's client-side requests; the permission request it
answers itself, because Star's cloud path does not answer it.

## What it does not prove

- A real model, a real runner, or genlabsapi. The relay is a local stand-in.
- Permission handling: Claude Code auto-approved the one command, and the
  relay would have auto-approved a prompt.
- Images, edits, diffs, plans, subagents or resume. The adapter supports
  them; `cloudTurn.apply` renders none of them.

## The frame log

`adapter-frames.jsonl` is every frame on the wire, both directions, written
by the relay. The update kinds the adapter sent in this turn:

| Kind | Count |
| --- | --- |
| `agent_message_chunk` | 51 |
| `tool_call` | 1 |
| `tool_call_update` | 3 |
| `available_commands_update` | 2 (41 commands) |
| `usage_update` | 5 |
| `session_info_update` | 1 |

Star renders the first four kinds of that list (it renders chunks, calls and
call updates; it drops the other three).

## Re-running it

Needs `node`, `python3` with `pyte`, `pillow` and `aiohttp`, and a `star`
binary built from this worktree.

```sh
# 1. the scripted model
python3 artifacts/claude-harness-spike/stub_anthropic.py 8791 /tmp/spike/requests.jsonl &

# 2. the adapter, behind a local stand-in for genlabsapi
ANTHROPIC_BASE_URL=http://127.0.0.1:8791 ANTHROPIC_API_KEY=sk-scripted \
  python3 artifacts/claude-harness-spike/local_acp_relay.py 8944 \
  /tmp/acp-adapter/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js \
  /tmp/spike/work /tmp/spike &

# 3. the real TUI in a pty, recording a cast
python3 artifacts/claude-harness-spike/cast.py bin/star /tmp/spike/home \
  /tmp/spike/work /tmp/spike/spike.cast http://127.0.0.1:8944

# 4. stills
python3 artifacts/claude-harness-spike/render_cast.py /tmp/spike/spike.cast \
  artifacts/claude-harness-spike/frames
python3 artifacts/render_flow.py artifacts/claude-harness-spike/flow.json
```

`probe_adapter.py` is the smaller check: it speaks ACP to the adapter with no
TUI at all and prints every frame, which is how the update-kind table above
was measured.

`spike.cast` is the raw escape stream of the recording, kept so the stills can
be cut again without re-running the turn.
