# Star Development Guide

## Project Overview

**Star** is a rebranded fork of [Crush](https://github.com/charmbracelet/crush) (by [Charm](https://charm.land)), built as a terminal-based AI coding assistant.

### Key Differences from Crush
- **Rust Launcher**: The entry point is a Rust binary (`star.exe`) in the `launcher/` directory that displays the splash banner (the STAR wordmark that a light sweeps across as it ignites, a shimmering hairline, and a twinkling starfield). Frames are composed into a cell buffer and diffed against the previous frame, so only changed cells are written — see `launcher/src/splash.rs`. It hands the terminal to the Go UI via a file-based handshake once the core reports it is ready, and coordinates in-place self-updates across every running instance via `launcher/src/coord.rs`.
- **Binary Names**: Deploys as `star.exe` (the launcher) and `star-core.exe` (the Go core).

### Branch and Release Policy

`main` is review-gated. Nothing lands on it except through a pull request
that `ccocks` has approved and merged. Merging *is* releasing: `release.yml`
runs on every push to `main`, computes the next `v0.1.N`, builds a bundle for
every OS, cuts the tag and publishes the GitHub release. A push to `main` is
a published release, not a private save.

The remotes in a real checkout — this is the part the old text got wrong:

| Remote | URL | What it is |
| --- | --- | --- |
| `origin` | `https://github.com/GenLabsAI/star.git` | `GenLabsAI/star`, the repo you push to. Safe for branches. |
| `genlabsai` | `https://github.com/GenLabsAI/star.git` | The same repository at the same URL: an alias of `origin`, not a second repo. |
| `upstream` | `https://github.com/charmbracelet/crush.git` | Charm's Crush. Read-only for us: never push, never open PRs there. |

An earlier version of this file called `origin` "upstream Crush" and told you
to push to `genlabsai` instead. Both were wrong: the blessed remote and the
forbidden one resolved to the same URL, so "push to `genlabsai`, never
`origin`" permitted exactly the push this policy forbids. Judge a remote by
the URL behind it, not by its name.

Ship a change like this:

1. Branch off the current `main`: `git switch -c feat/<short-name>`
   (`fix/`, `docs/`, `chore/` and `refactor/` are equally fine).
2. Commit whenever a logical unit of work is complete, in semantic commits
   (`feat:`, `fix:`, `docs:`, `chore:`, `refactor:`, `sec:`), one line where
   possible.
3. Push the branch to `origin` and open a PR against `main`. This is routine
   and needs no confirmation: `git push -u origin HEAD` then
   `gh pr create --base main --fill`.
4. Wait for review. `ccocks` approves and merges. You may not approve or
   merge your own PR, and you may not push to `main` to get around the gate.
5. Never push `main` to any remote. Never push tags (`release.yml` owns
   them), never force-push, never rewrite shared history, and never push to
   someone else's branch.

`task hooks:install` points `core.hooksPath` at `.githooks`, where
`.githooks/pre-push` refuses to update `refs/heads/main` unless
`STAR_ALLOW_MAIN_PUSH=1` is set. That hook is a speed bump for a distracted
operator, not a control: `git push --no-verify` skips it, a fresh clone that
never ran `task hooks:install` has no hook at all, and any other Git client
ignores it. The server-side ruleset on `main` is the control — see
[`docs/main-ruleset.md`](docs/main-ruleset.md) for the exact settings and
what `ccocks` has to click.

### Release Verification

The release pipeline is the only source of truth about a released build, and
it publishes only from merged `main`. Do the release loop without waiting for
the user, but never break the review gate to do it:

1. Push the branch and open the PR. `build.yml` and `ci.yml` run on pull
   requests, so the compiled proof for an unmerged change is a green PR run
   at that commit. Those workflows do not publish a downloadable bundle;
   release artifacts come only from `release.yml` on `main`.
2. Once `ccocks` merges, `release.yml` tags the next `v0.1.N` and publishes
   the bundles. `gh release list` shows the newest version, and
   `gh release view <tag> --json targetCommitish` shows the commit it came
   from, so you can confirm the merge is in it.
3. Download the artifact for the machine you are on and run it in a pty, then
   report what you observed:

   - Linux: `star-linux-amd64.tar.gz` or `star-linux-arm64.tar.gz`, which
     unpack to `star` and `star-core`.
   - macOS: `star-darwin-amd64.tar.gz` or `star-darwin-arm64.tar.gz`.
   - Windows: `star-windows-amd64.zip`, which contains `star.exe` and
     `star-core.exe`.

4. Do not claim a feature works from source inspection, local tests or a
   locally built binary. If the change is not merged yet, say exactly that:
   "verified against the PR run at commit X; released-binary verification is
   blocked on review and merge", and name the step that was blocked. Never
   push `main` to force a release so the check can pass.
5. If a released build is wrong, fix it on a branch and open another PR. To
   re-run a release for merged `main` (a failed or skipped pipeline), use
   `task release`, which dispatches `release.yml` for `main` without pushing
   `main`.

---

Crush connects to LLMs and gives them tools to read, write, and execute code. It supports multiple providers (Anthropic, OpenAI, Gemini, Bedrock, Copilot, Hyper, MiniMax, Vercel, and more), integrates with LSPs for code intelligence, and supports extensibility via MCP servers and agent skills.

The module path is `github.com/charmbracelet/crush`.

## Architecture

```
main.go                            CLI entry point (cobra via internal/cmd)
internal/
  app/app.go                       Top-level wiring: DB, config, agents, LSP, MCP, events
  cmd/                             CLI commands (root, run, login, models, stats, sessions)
  config/
    config.go                      Config struct, context file paths, agent definitions
    load.go                        crushrc and crush.json loading and validation
    provider.go                    Provider configuration and model resolution
  shellconfig/                      Bash-powered config format (crushrc builtins)
  agent/
    agent.go                       SessionAgent: runs LLM conversations per session
    coordinator.go                 Coordinator: manages named agents ("coder", "task")
    hooked_tool.go                 Decorator that runs PreToolUse hooks before tool execution
    prompts.go                     Loads Go-template system prompts
    templates/                     System prompt templates (coder.md.tpl, task.md.tpl, etc.)
    tools/                         All built-in tools (bash, edit, view, grep, glob, etc.)
      mcp/                         MCP client integration
  hooks/                           Hook engine: runs user shell commands on hook events
    hooks.go                       Decision types, aggregation logic, event constants
    runner.go                      Parallel hook execution, timeout, dedup
    input.go                       Stdin payload builder, env vars, stdout parsing (Crush + Claude Code compat)
  session/session.go               Session CRUD backed by SQLite
  message/                         Message model and content types
  db/                              SQLite via sqlc, with migrations
    sql/                           Raw SQL queries (consumed by sqlc)
    migrations/                    Schema migrations
  lsp/                             LSP client manager, auto-discovery, on-demand startup
  ui/                              Bubble Tea v2 TUI (see internal/ui/AGENTS.md)
  permission/                      Tool permission checking and allow-lists
  pinentry/                        GPG pinentry: terminal handover watcher, plus the integrated
                                   pinentry (native passphrase dialogs via loopback pinentry)
  sshaskpass/                      Integrated SSH askpass: OpenSSH credential prompts and security key
                                   touches rendered as native dialogs and warnings
  skills/                          Skill file discovery and loading
  shell/                           Bash command execution with background job support
  event/                           Telemetry (PostHog)
  pubsub/                          Internal pub/sub for cross-component messaging
  filetracker/                     Tracks files touched per session
  history/                         Prompt history
```

### Key Dependency Roles

- **`charm.land/fantasy`**: LLM provider abstraction layer. Handles protocol
  differences between Anthropic, OpenAI, Gemini, etc. Used in `internal/app`
  and `internal/agent`.
- **`charm.land/bubbletea/v2`**: TUI framework powering the interactive UI.
- **`charm.land/lipgloss/v2`**: Terminal styling.
- **`charm.land/glamour/v2`**: Markdown rendering in the terminal.
- **`charm.land/catwalk`**: Snapshot/golden-file testing for TUI components.
- **`sqlc`**: Generates Go code from SQL queries in `internal/db/sql/`.

### Key Patterns

- **Config is a Service**: accessed via `config.Service`, not global state.
- **Tools are self-documenting**: each tool has a `.go` implementation and a
  `.md` description file in `internal/agent/tools/`.
- **System prompts are Go templates**: `internal/agent/templates/*.md.tpl`
  with runtime data injected.
- **Context files**: Crush reads AGENTS.md, CRUSH.md, CLAUDE.md, GEMINI.md
  (and `.local` variants) from the working directory for project-specific
  instructions.
- **Bash config format**: Crush's primary config format is `crushrc` — a
  Bash script using builtins (`provider`, `model`, `mcp`, `lsp`,
  `permissions`, `hook`, `options`) to define config. `crush.json` is still
  supported but is deprecated in favor of `crushrc` and may be removed in a
  future release. Shell config files are discovered alongside JSON configs
  and deep-merged through the same pipeline. Builtins are registered via
  `shell.RegisterBuiltin` and gated by a `ConfigBuilder` on the context —
  they are no-ops during normal bash tool execution. See
  `internal/shellconfig/`.
- **Persistence**: SQLite + sqlc. All queries live in `internal/db/sql/`,
  generated code in `internal/db/`. Migrations in `internal/db/migrations/`.
- **Pub/sub**: `internal/pubsub` for decoupled communication between agent,
  UI, and services.
- **Hooks**: User-defined shell commands in `crushrc` (or `crush.json`)
  that fire before tool execution. The engine (`internal/hooks/`) is
  independent of fantasy and agent — it takes inputs, runs commands,
  returns decisions. The `hookedTool` decorator in
  `internal/agent/hooked_tool.go` wraps tools at the coordinator level.
  Hooks run before permission checks. See `HOOKS.md` for the user-facing
  protocol.
- **CGO disabled**: builds with `CGO_ENABLED=0` and
  `GOEXPERIMENT=greenteagc`.

## Build/Test/Lint Commands

- **Build**: `go build .` or `go run .`
- **Test**: `task test` or `go test ./...` (run single test:
  `go test ./internal/llm/prompt -run TestGetContextFromPaths`)
- **NEVER run `go test ./...` or multiple test packages at once on this
  machine.** The Go linker spawns one process per package and each
  consumes ~1 GB of RAM, which freezes the PC. To verify a build is
  correct, always use `go build ./...` instead. Run tests only for a
  single specific package and test at a time, e.g.
  `go test ./internal/config -run TestName`.
- **Update Golden Files**: `go test ./... -update` (regenerates `.golden`
  files when test output changes)
  - Update specific package:
    `go test ./internal/tui/components/core -update` (in this case,
    we're updating "core")
- **Lint**: `task lint:fix`
- **Splash guard**: `go run ./tools/splashguard` (required after any splash
  or handoff change; see the launcher section below)
- **Format**: `task fmt` (`gofumpt -w .`)
- **Modernize**: `task modernize` (runs `modernize` which makes code
  simplifications)
- **Dev**: `task dev` (runs with profiling enabled)

## Code Style Guidelines

- **Imports**: Use `goimports` formatting, group stdlib, external, internal
  packages.
- **Formatting**: Use gofumpt (stricter than gofmt), enabled in
  golangci-lint.
- **Naming**: Standard Go conventions — PascalCase for exported, camelCase
  for unexported.
- **Types**: Prefer explicit types, use type aliases for clarity (e.g.,
  `type AgentName string`).
- **Error handling**: Return errors explicitly, use `fmt.Errorf` for
  wrapping.
- **Context**: Always pass `context.Context` as first parameter for
  operations.
- **Interfaces**: Define interfaces in consuming packages, keep them small
  and focused.
- **Structs**: Use struct embedding for composition, group related fields.
- **Constants**: Use typed constants with iota for enums, group in const
  blocks.
- **Testing**: Use testify's `require` package, parallel tests with
  `t.Parallel()`, `t.SetEnv()` to set environment variables. Always use
  `t.Tempdir()` when in need of a temporary directory. This directory does
  not need to be removed.
- **JSON tags**: Use snake_case for JSON field names.
- **File permissions**: Use octal notation (0o755, 0o644) for file
  permissions.
- **Log messages**: Log messages must start with a capital letter (e.g.,
  "Failed to save session" not "failed to save session").
  - This is enforced by `task lint:log` which runs as part of `task lint`.
- **Comments**: End comments in periods unless comments are at the end of the
  line.

## Testing with Mock Providers

When writing tests that involve provider configurations, use the mock
providers to avoid API calls:

```go
func TestYourFunction(t *testing.T) {
    // Enable mock providers for testing
    originalUseMock := config.UseMockProviders
    config.UseMockProviders = true
    defer func() {
        config.UseMockProviders = originalUseMock
        config.ResetProviders()
    }()

    // Reset providers to ensure fresh mock data
    config.ResetProviders()

    // Your test code here - providers will now return mock data
    providers := config.Providers()
    // ... test logic
}
```

## Formatting

- ALWAYS format any Go code you write.
  - First, try `gofumpt -w .`.
  - If `gofumpt` is not available, use `goimports`.
  - If `goimports` is not available, use `gofmt`.
  - You can also use `task fmt` to run `gofumpt -w .` on the entire project,
    as long as `gofumpt` is on the `PATH`.

## Comments

- Comments that live on their own lines should start with capital letters and
  end with periods. Wrap comments at 78 columns.

## Committing

- ALWAYS use semantic commits (`fix:`, `feat:`, `chore:`, `refactor:`,
  `docs:`, `sec:`, etc).
- Try to keep commits to one line, not including your attribution. Only use
  multi-line commits when additional context is truly necessary.

## Working on the TUI (UI)

Anytime you need to work on the TUI, read `internal/ui/AGENTS.md` before
starting work. For visual proof, load the project skill at
`.agents/skills/tui-walkthrough/SKILL.md`.

## Styling System

The styling system lives in `internal/ui/styles/` and is organized into
three layers:

- **`quickstyle.go`**: The stable base theme builder. `quickStyle(opts)`
  constructs a `Styles` struct from `quickStyleOpts` — a palette of
  design tokens (primary, secondary, fgBase, bgBase, success, error, etc.).
  `quickStyle` must be fully token-driven: never hardcode specific
  `tone.*` colors here (except Chroma syntax highlighting, which is
  pending tokenization). This lets any theme reuse the base without
  inheriting Charmtone-specific colors.
- **`themes.go`**: Defines concrete themes. Each theme function (e.g.
  `CharmtonePantera`) calls `quickStyle` with its palette, then applies
  theme-specific overrides as needed.
- **`styles.go`**: Defines the `Styles` struct and its documentation —
  the shape of what `quickStyle` produces.

**Adding theme-specific overrides**: When a style genuinely needs a
color that doesn't fit the token model (e.g. the bang prompt uses
Salt/Hazy/Larple), keep `quickStyle` on the closest semantic token and
override only the differing colors in the theme function:

```go
func CharmtonePantera() Styles {
	s := quickStyle(quickStyleOpts{ /* palette */ })

	// Override only the colors that differ from the token defaults.
	s.Editor.PromptBangIconFocused = s.Editor.PromptBangIconFocused.
		Foreground(tone.Salt).
		Background(tone.Hazy)

	return s
}
```

**Adding a new theme**: Add a function in `themes.go` that returns the
result of `quickStyle` with a `quickStyleOpts` palette (plus any needed
overrides), then wire it into `ThemeForProvider`.

## Launcher / Splash Screen Architecture

The user-facing binary is called **Star** (not Crush). The startup uses a
two-binary architecture for instant perceived startup:

```
star.exe (Rust launcher, ~200KB)
  ├── Instantly prints a gold splash on the alt screen
  └── Spawns star-core.exe (Go) with inherited stdio

star-core.exe (Go, main.go -> internal/cmd)
  ├── internal/cmd/splash.go: splashModel (Bubble Tea)
  │   Shows animated spinner while workspace loads async
  └── internal/cmd/root.go: wires splash -> tea.Program
```

### Why Two Binaries

Go binaries have a ~1-2s startup overhead (runtime init, config loading).
The Rust launcher (`launcher/`) is <1ms to first paint. It switches to the
alt screen and shows "⠈ Star" in gold, then exec's the Go core. The Go
`splashModel` takes over the same alt screen buffer seamlessly. The core never
enters that screen a second time: the launcher sets
`STAR_LAUNCHER_ALT_SCREEN=1`, and the core filters the redundant mode change
out of its renderer output. A repeated entry rebuilds the buffer at the launch
size on Windows Terminal and clears it on xterm; see
`launcher/SPLASH_REGRESSIONS.md` section 9.

### Splash code is pinned

`launcher/SPLASH_REGRESSIONS.md` is required reading before touching anything
in this area. The files that implement the splash and the launcher/core
handoff are pinned in `launcher/splash_contract.json`; CI and
`go test ./internal/cmd` fail on any edit until you re-pin deliberately:

```sh
go run ./tools/splashguard -update -reason "what changed and why it is safe"
```

Never re-pin without a reason, never weaken or delete a test named in
`internal/splashguard/splashguard.go`, and never "simplify" the splash, the
handoff sequences or the first-fullscreen frame to make another change
easier. A splash bug that comes back is a bug in a contract, not in the
animation.

### Key Files

- `launcher/src/main.rs` — Rust launcher source
- `launcher/Cargo.toml` — builds as `star.exe`
- `internal/cmd/splash.go` — Go splash model (animated spinner)
- `internal/cmd/root.go` — wires `splashModel` into `tea.Program`

### Build

```sh
# Build Go core (bin/ is gitignored, so build output never lands in the tree)
go build -o bin/star-core.exe ./main.go

# Build Rust launcher
cd launcher && cargo build --release
# Output: launcher/target/release/star.exe

# Deploy: place star.exe and star-core.exe side by side
# (bin/star-core.exe next to star.exe)
```

## Desktop and Web UI (Paseo)

The GUI is upstream [`getpaseo/paseo`](https://github.com/getpaseo/paseo), not
code in this repo: no submodule, no patch overlay and no installer build here.
Star is one ACP provider in Paseo's config, so the desktop app and the web UI
the daemon serves both list it from that single entry.

- `internal/cmd/paseo.go` — `star paseo` merges that entry into
  `$PASEO_HOME/config.json`, naming the launcher by its absolute path so no
  PATH setup is needed; `--check` and `--print` never write.
- `launcher/src/desktop.rs` — runs `star-core paseo` on every launch (before
  any network lookup, so it is local and never skipped), installs Paseo's latest
  desktop app silently per-user from Paseo's releases, and owns the Windows
  Start Menu shortcut. Everything logs to `~/bin/desktop.log`.
- `clients/paseo-star/README.md` — the wiring, and what both clients read.
- `demo/paseo-star/` — a Star-scoped daemon plus its web UI.

Keep the config merge in Go, not in the launcher: the launcher only spawns
`star-core paseo`, so the core owns the JSON surgery and its tests.

### Important Notes

- The Go path for portable Go is: `C:/Users/leroy/tools/go/go/bin/go.exe`
- The product is called **Star**, not Crush. The repo name is `crush-repo`
  but the user-facing name is Star.
- No admin access on this machine; all tools are portable installs.
- Rust (cargo) is available on PATH.
- CGO is disabled (`CGO_ENABLED=0`).
