# Upstream sync notes

Star is a fork of [charmbracelet/crush](https://github.com/charmbracelet/crush).
This file is the one place where a merge conflict against upstream is decided.
`scripts/sync-upstream.sh` reads it on every run and applies the rule it finds.
If a rule is missing, the run stops and changes nothing.

## State

last-synced-upstream: 42d8fb5cbf42bc8b0e87cf703a79411fc9ea82b4

The script rewrites the line above after a merge that builds and passes the
tests. Do not edit it by hand.

## How a run works

1. `upstream/sync` is merged with `upstream/main`. `main` is never touched.
2. Every conflicted path is looked up in the rules below.
3. The merge is committed only if `go build ./...` and `go test ./...` pass.
   On any failure the merge is aborted and the tree is left as it was.
4. The workflow pushes `upstream/sync` and opens or updates one pull request
   into `main`. It never pushes `main` and never merges the pull request.

## Rule types

| rule | what the script does |
| --- | --- |
| `keep-star` | Takes Star's side of every hunk in the file. |
| `take-upstream` | Takes upstream's side of every hunk in the file. |
| `drop` | Star deleted the file on purpose; keep it deleted. |
| `command: <cmd>` | Takes Star's side, then runs `<cmd>` to regenerate the file. |
| `merge` | Takes Star's side, then marks the file as needing review in the report. Use it where both sides changed the same code and the merge has to be done by hand. |

A path with no rule stops the run.

## Rules

### .github/workflows/release.yml

- rule: keep-star
- why: Star releases the Rust launcher plus `star-core` for five targets.
  Upstream's release job publishes Crush packages with goreleaser, which Star
  does not use.

### README.md

- rule: keep-star
- why: Star's README describes the two-binary product and its own install
  steps. Upstream's README describes Crush.

### internal/agent/templates/coder.md.tpl

- rule: merge
- why: Star renames the product in the prompt ("You are Star"). Upstream keeps
  adding template helpers at the top of the file.
- how: keep Star's first line and take the rest of upstream's template body.

### internal/agent/tools/bash.md.tpl

- rule: take-upstream
- why: The tool description is upstream's text. Star only adds the `timeout`
  and `keyword` lines for its own `job_output` parameters.

### internal/agent/tools/job_output.md

- rule: drop
- why: Star replaced this file with `job_output.md.tpl`, which needs the
  report flag.

### internal/agent/agent.go

- rule: merge
- why: Star adds the yeehaw autopilot helpers and per-session model choice.
  Upstream refactors the run loop and the `SessionAgentCall` fields.
- how: take upstream's `Model` field and `Summarize` signature. Keep
  `yeehawShouldTerminate`, `buildYeehawTranscript` and `generateYeehawPrompt`.
  A session's model reaches a run through `call.Model`.

### internal/agent/coordinator.go

- rule: merge
- why: Star adds wakeups, the team tool, worktrees and search. Upstream adds
  `ToolProgress`, session roots and `MainAgent`.
- how: keep Star's fields and options, take upstream's new ones, and keep both
  `SetSessionModels` (Star's plural form) and `SetSessionModel`.

### internal/agent/tools/bash.go

- rule: merge
- why: Star reads the permission mode per session; upstream reads it from the
  permission service.
- how: keep Star's `permissions.SessionMode(sessionID)` and upstream's
  `shell.Approve` block handling.

### internal/agent/tools/job_kill.go

- rule: keep-star
- why: Star bounds the kill with the turn's context and reports
  `shell.ErrJobStillRunning` instead of blocking.

### internal/agent/tools/job_output.go

- rule: merge
- why: Star adds `wait`, `timeout` and `keyword`; upstream adds job reports.
- how: keep Star's three parameters and upstream's `endRead` bookkeeping.

### internal/agent/tools/lsp_rename.go

- rule: take-upstream
- why: Upstream's `PlanEdit`/`Prepare`/`Apply` flow asks for permission and
  records file versions. Star's older permission block is a subset of it.

### internal/agent/tools/lsp_replace_symbol.go

- rule: take-upstream
- why: Same as `lsp_rename.go`.

### internal/agent/tools/tools.go

- rule: merge
- why: The import block differs only because each side uses a different
  package. Keep both imports.

### internal/agent/tools/crush_info_test.go

- rule: take-upstream
- why: Upstream replaced the `cfg.Overrides()` writes with
  `cfg.UpdateOverrides`.

### internal/app/app.go

- rule: merge
- why: Star adds update polling and the wakeup publishers; upstream adds the
  tool-progress subscription and session roots.
- how: keep both subscriptions and pass both sets of coordinator options.

### internal/backend/*

- rule: merge
- why: Star owns this package. Upstream changes the config and coordinator API
  it calls.
- how: take upstream's API (`UpdateOverrides`, `SessionModel(ctx, id)`,
  `Summarize` with a model) and keep Star's yeehaw and YOLO fields.

### internal/proto/proto.go

- rule: take-upstream
- why: The JSON tags are upstream's wire format.

### internal/server/*

- rule: merge
- why: Star owns this package. Test fakes must implement the merged
  coordinator interface.

### internal/shell/background.go

- rule: merge
- why: Star adds `KillContext` and `ErrJobStillRunning`; upstream adds
  `JobScope`.
- how: keep both. `Kill` takes a context and calls `KillContext`.

### internal/workspace/app_workspace.go

- rule: merge
- why: Star adds cloud-run cancel and busy checks. Upstream changes the
  coordinator and app accessors.
- how: keep Star's checks and use upstream's `w.app.Agent()`.

### internal/cmd/root.go

- rule: merge
- why: Star adds `--yeehaw` and the splash handoff; upstream adds `--normal`,
  `--clean`, the resume token and `setupLocalWorkspace`.
- how: keep Star's flags and splash flow, take upstream's new functions, and
  write permission overrides through `UpdateOverrides`.

### internal/cmd/login.go

- rule: merge
- why: Star renames the product; upstream adds plugin-declared providers.
- how: keep "Star" wording and add upstream's plugin sentence.

### internal/cmd/server.go

- rule: merge
- why: Star renames the log line; upstream adds the spawned-server idle
  shutdown. Keep both.

### internal/cmd/plugin.go

- rule: take-upstream
- why: Upstream's GitHub-based plugin system replaces Star's local-directory
  install.

### internal/plugins/*

- rule: take-upstream
- why: Same as `internal/cmd/plugin.go`.

### internal/config/load.go

- rule: take-upstream
- why: Star's local plugin manifest merge is gone; upstream's loader is the
  only one left.

### internal/config/load_test.go

- rule: take-upstream
- why: Same as `internal/config/load.go`.

### internal/ui/*

- rule: merge
- why: Star adds the automated badge, steer-a-running-turn, the memory dialog
  and the yeehaw presentation. Upstream rewrites the render pipeline, the list
  rows and the animation clock.
- how: take upstream's structure and re-express Star's behaviour in it. Keep
  Star's product name in user-facing text.

### internal/ui/styles/styles.go

- rule: merge
- why: Star adds `ForkButton`; upstream adds channel styles. Keep both.

## Removed on purpose

- `internal/config/plugins_test.go` tested Star's local plugin manifest. The
  manifest is gone, so the test went with it. Upstream's plugin tests cover
  the replacement.
