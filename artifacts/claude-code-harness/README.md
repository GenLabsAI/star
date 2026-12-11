# Claude Code harness on star's terminal UI (stage 1: local)

This folder is proof that the real Claude Code harness drives star's own
Bubble Tea UI on a real task, on the user's own machine.

## What ran

- star core built from this branch, run in tmux at 140x45.
- `@agentclientprotocol/claude-agent-acp@0.117.1` (the ACP adapter around
  Claude Code) started by star as a child process, working in `project/`.
- Turn enabled with the command palette entry **Claude Code Harness**
  (`/harness`). The status bar shows the **CLAUDE CODE** badge.
- Prompt: *"Read greet.py, fix the bug so it prints Hello, world!, run it
  with python3, then tell me what you changed."*
- Claude Code read the file, ran the broken script, asked star's own
  **Permission Required** dialog before editing, edited the file, ran it
  again, and answered inside star's transcript.

`transcript.txt` is the stored star transcript for the turn, read back
from the session database. The tool calls, the failing run and the final
answer are star's own message parts, not a mock.

## Frames

Each frame has the raw screen with ANSI (`frame-*.ansi`), plain text
(`frame-*.txt`), a cell grid (`tui-harness-*.json`) and a PNG
(`tui-harness-*.png`):

1. `01-first-run` — first launch, project init prompt.
2. `02-chat-ready` — chat ready.
3. `03-command-palette` — the palette entry for the harness.
4. `04-harness-on` — harness mode on.
5. `05-permission` — Claude Code's edit request in star's permission
   dialog (path shown).
6. `06-tools` — tools running.
7. `07-final` — the finished turn: steps, the edit, the answer, and the
   CLAUDE CODE badge.

## Model access in this sandbox

Claude Code speaks the Anthropic Messages API. The genlabs gateway speaks
OpenAI chat completions only, and this machine has no Claude login. For
the proof run only, `anthropic-adapter.py` (a local LiteLLM-backed
shim) translated the harness's requests to the gateway. **It is proof
scaffolding, not star code.** On a machine with a Claude Code login (or
`ANTHROPIC_API_KEY`), the harness talks to Claude directly and the shim
is not used.

## How to reproduce

```sh
go build -o /tmp/star-core .
# With a Claude Code login on this machine (no shim needed):
tmux new-session -d -s star -x 140 -y 45 /tmp/star-core
# In the TUI: run "Claude Code Harness" from the command palette, then type a task.
```

Capture helper: `tools/harness-proof/capture.py` plus
`tools/harness-proof/ansi2grid.py`, then
`python3 artifacts/render_tui.py --pattern 'tui-harness-*.json' artifacts/claude-code-harness`.
