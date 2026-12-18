---
title: Named Agents
summary: Define your own named subagents with their own instructions, model, tools and permission mode.
description: Discover named agent definitions from project and user directories, set their fields, pick one by name, and call one with the agent tool.
tags: Agents, Subagents, agent tool, definitions
---

Named agents are reusable helpers with their own instructions, model, allowed
tools and permission mode. Define one in a markdown file, then call it by name
from the agent tool or pick it in the commands picker.

### Where definitions live

Crush looks for `.md` files in these project directories:

- `.agents/agents`
- `.crush/agents`
- `.claude/agents`
- `.cursor/agents`

It also looks in the git root when you run from a subdirectory. User-level
definitions live in:

- `~/.config/crush/agents`
- `~/.config/agents/agents`
- `~/.agents/agents`
- `~/.claude/agents`

A project definition wins over a user-level definition with the same name.
Definitions are skipped in clean mode, like other project config.

### Definition format

A definition is markdown with YAML frontmatter. The body is the agent's
instructions.

```markdown
---
name: reviewer
description: Reviews a change for bugs, regressions and missing tests.
model: large
tools: view, grep, glob, ls
permission_mode: plan
---

You are a careful code reviewer. Read the change and the code around it.
Report each finding with its file path and line number.
```

| Field | Meaning |
| --- | --- |
| `name` | The name used to call the agent. Defaults to the file name. Letters, digits and single hyphens only. |
| `description` | Shown in the picker and in the agent tool description. |
| `model` | `large`, `small`, `provider/model`, or a model ID offered by an enabled provider. Omit to use the subagent model. |
| `tools` or `allowed_tools` | Comma-separated list or YAML list of tool names. Omit for the read-only task tools plus bash. |
| `permission_mode` | `plan`, `sysadmin` or `yeehaw`. Omit to inherit the parent's mode. |

The names `coder`, `plan` and `task` are reserved for the built-in agents.

### Calling a named agent

The `agent` and `agent_dispatch` tools take a `name` parameter. The model sees
the available names in the tool description and can call one directly:

```json
{"name": "reviewer", "prompt": "Review the changes on this branch."}
```

A named agent runs in its own session with its own instructions and tools. In
plan mode it is still read-only and cannot run bash. Its permission mode
applies unless the parent is in plan mode.

### Picking a named agent

Open the commands picker (`/`), switch to the **Agents** tab, and choose a
named agent to make it the main agent. The picker lists each named agent by
name with its description. The agent tool can still call any named agent as a
subagent.

The repository ships with one example: [`.agents/agents/reviewer.md`](https://github.com/GenLabsAI/star/blob/main/.agents/agents/reviewer.md).
