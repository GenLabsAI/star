Run a subagent in its own context and block until it returns one result. Use it to keep your context clean or to fan out independent work: several calls in one message run concurrently (up to 5).

`access`: `read` (default) gets glob, grep, ls, view, bash, and LSP tools, and cannot edit. `write` adds editing tools for a self-contained change. In plan mode subagents are read-only and also lack bash. Give parallel write subagents non-overlapping scopes. Subagents cannot launch subagents.

The prompt is all it sees, not your conversation or other subagents. Write a standalone brief with an explicit scope, what to do, and what to return.

Set `name` to run one of the named agents listed at the end of this description instead of the built-in helper. A named agent uses its own instructions, allowed tools, model and permission mode from its definition; `access` is ignored. In plan mode a named agent is still read-only and lacks bash.

You get one response and cannot follow up. If the work needs back-and-forth, do it yourself.
