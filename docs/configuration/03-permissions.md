---
title: Allowing Tools
summary: Decide which tools run silently, which need approval, and which stay completely hidden.
description: Configure Crush permissions with allow, deny, safe, block, and unblock commands, understand read-only Bash safeguards, disable built-in and MCP tools, and use permission hooks to refuse a call.
tags: Allowing Tools, permissions allow, permissions deny, permissions safe, permission hooks
---

Star never asks for permission before running a tool call. Every run works the
same way. A permission hook is the only way to refuse a call: see
[Hooks](/integrations/hooks). The allow list below still marks tools that run
without a permission request hook, so you can leave a hook and still let the
safe tools through.

<code-group>

```bash title="crushrc"
permissions allow view ls grep edit mcp_context7_get-library-doc
```

```json title="crush.json"
{
  "permissions": {
    "allowed_tools": ["view", "ls", "grep", "edit", "mcp_context7_get-library-doc"]
  }
}
```

</code-group>

The `bash` tool additionally runs a small set of read-only commands (`ls`,
`pwd`, `git status`, `git log`, …) as they are. Crush parses the command to
decide, so it applies only when the whole command is provably inert: a
redirection, a variable assignment, a command substitution, a pipeline, or an
argument that mutates state (`git branch -D`, `git remote set-url`) still goes
through the permission hook.

### Disabling Built-In Tools

You can also deny tools, hiding then from the agent entirely:

<code-group>

```bash title="crushrc"
permissions deny bash sourcegraph
```

```json title="crush.json"
{
  "options": { "disabled_tools": ["bash", "sourcegraph"] }
}
```

</code-group>

A denied tool isn't merely prompted for: the agent never sees it. If a tool is
both allowed and denied, deny wins.

To disable tools from MCP servers, see the [MCP config section](/integrations/mcps).

## Shell Commands

Three more subcommands act on the commands the `bash` tool runs rather than on
whole tools.

`permissions safe` adds command lines that run without a prompt. Each entry is
matched exactly: `"go build"` covers `go build` and nothing more, so
`go build -o /usr/local/bin/thing` still asks. Quote a command line that has
arguments so it stays one entry.

Crush also keeps a built-in list of dangerous commands, such as `curl`, `ssh`,
`sudo`, and package managers. A dangerous command is refused, and the agent is
told why. Sysadmin and yeehaw mode skip this block list. `permissions block`
adds commands to that list, and `permissions unblock` removes them, built-in
ones included.

<code-group>

```bash title="crushrc"
permissions safe "go build" "cargo check"
permissions block kubectl terraform
permissions unblock curl
```

```json title="crush.json"
{
  "permissions": {
    "safe_commands": ["go build", "cargo check"],
    "blocked_commands": ["kubectl", "terraform"],
    "allowed_commands": ["curl"]
  }
}
```

</code-group>

Adding the same value twice has no effect.

### Refusing a call

Write a `PermissionRequest` or `PreToolUse` hook that returns `decision:
"deny"`. Star tells the agent the call was refused and the run carries on, so
the agent can try another way. Nothing else stops a tool call. See
[Hooks](/integrations/hooks) for the event fields and examples.

The old `-y`, `--yolo`, and `--normal` flags no longer select a mode. Each one
prints a sentence that says the mode is gone and then starts the run normally.

