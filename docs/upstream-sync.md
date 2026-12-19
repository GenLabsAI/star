# Upstream sync notes

Star is a fork of [charmbracelet/crush](https://github.com/charmbracelet/crush).
This file is the one place where a merge conflict against upstream is decided.
`scripts/sync-upstream.sh` reads it on every run and applies the rule it finds.
If a rule is missing, the run stops and changes nothing.

## State

last-synced-upstream: 4a8f66b80cc15a9000c534bbfc27e5a5b4fe94c7

The script rewrites the line above after a merge that builds and passes the
tests. Do not edit it by hand.

## How a run works

1. `upstream/sync` is merged with `upstream/main`. `main` is never touched.
2. Every conflicted path is looked up in the rules below.
3. The merge is committed only if `go build ./...` and `go test ./...` pass.
   On any failure the merge is aborted and the tree is left as it was.
4. The workflow pushes `upstream/sync` and opens or updates one pull request
   into `main`. It never pushes `main`. When the build and the tests pass it
   marks the pull request ready, merges it into `main`, waits for the release
   to publish a tag, and leaves one short comment with that tag. A failed
   build or test stops the run before any of this, so a red run never
   merges.

## GitHub permissions

The workflow uses the repository's `GITHUB_TOKEN` with `contents: write` and
`pull-requests: write`. That is enough to push `upstream/sync`, open its pull
request and merge it, unless a branch protection rule requires an approving
review or a different status check. A push or merge made with `GITHUB_TOKEN`
does not start other workflows, so the merge step runs `release.yml` itself
with `gh workflow run` and waits for the tag. If the organization blocks
`GITHUB_TOKEN` from merging, add a fine-grained personal access token (or a
GitHub App token) as the workflow secret `UPSTREAM_SYNC_TOKEN`, with contents
and pull-request write access, and use it in place of `GITHUB_TOKEN` for the
merge and dispatch steps.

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

### go.sum

- rule: command: go mod tidy
- why: Generated checksum file. Both sides change it when dependencies change,
  and `go.mod` merges cleanly.
- how: regenerate it from the merged `go.mod` with `go mod tidy`.

### README.md

- rule: keep-star
- why: Star's README describes the two-binary product and its own install
  steps. Upstream's README describes Crush.

### internal/agent/templates/coder.md.tpl

- rule: merge
- why: Star renames the product in the prompt ("You are Star"). Upstream keeps
  adding template helpers at the top of the file.
- how: keep Star's first line and take the rest of upstream's template body.

### internal/agent/common_test.go

- rule: merge
- why: Both sides build the same test session agent with different tool
  constructors. Keep Star's permission-aware tools and main's model helper
  signatures.
- how: take main's HTTP client helper and HEAD's upstream tool constructors.

### internal/agent/tools/monitor.go

- rule: merge
- why: Star owns the monitor tool; upstream changes the background shell
  `Start` signature.
- how: keep Star's wakeup flow and pass the job scope and
  `config.DefaultMaxBackgroundJobs` to `Start`.

### internal/agent/tools/bash.md.tpl

- rule: take-upstream
- why: The tool description is upstream's text. Star only adds the `timeout`
  and `keyword` lines for its own `job_output` parameters.

### internal/agent/tools/job_output.md

- rule: drop
- why: Star replaced this file with `job_output.md.tpl`, which needs the
  report flag.

### internal/config/config.go

- rule: merge
- why: Star adds `WorktreeIsolation` and upstream adds `RedactSecrets` to
  `Options`.
- how: keep both option fields (`WorktreeIsolation` and `RedactSecrets`).

### internal/ui/notification/osc.go

- rule: take-upstream
- why: Upstream replaced the custom OSC 99/777 writer with
  `tea.SendNotification`, which picks OSC 99, OSC 777, or OSC 9 from terminal
  support. Star's only change was the old writer's app name.
- how: keep upstream's `OSCBackend` and `Send`.

### internal/agent/agent.go

- rule: merge
- why: Star adds the yeehaw autopilot helpers and per-session model choice.
  Upstream refactors the run loop and the `SessionAgentCall` fields.
- how: take upstream's `Model` field and `Summarize` signature. Keep
  `yeehawShouldTerminate`, `buildYeehawTranscript` and `generateYeehawPrompt`.
  A session's model reaches a run through `call.Model`. Keep upstream's
  `uniqueMessageToolCallIDs` call after Star's steered-prompt insertion.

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
- how: keep Star's three parameters, upstream's `endRead` bookkeeping and
  upstream's `newProgressReporter(ctx, ...)` call.

### internal/agent/tools/lsp_rename.go

- rule: take-upstream
- why: Upstream's `PlanEdit`/`Prepare`/`Apply` flow asks for permission and
  records file versions. Star's older permission block is a subset of it.

### internal/agent/tools/lsp_replace_symbol.go

- rule: take-upstream
- why: Same as `lsp_rename.go`.

### internal/client/proto.go

- rule: merge
- why: Star adds the channel injection path and main adds turn delivery;
  upstream changes nothing a client should decide.
- how: keep main's `Channel` and `Delivery` fields and the six-argument
  `SendMessage`. The server sets the channel; the client only names delivery.

### internal/agent/tools/tools.go

- rule: merge
- why: The import block differs only because each side uses a different
  package. Keep both imports. Upstream's `NewPermissionDeniedResponse` takes
  the response metadata; Star's took the context so a permission hook's
  denial reason reaches the model.
- how: one helper, `NewPermissionDeniedResponse(args ...any)`: a
  `context.Context` argument supplies the hook reason, any other argument is
  attached as metadata. Both call styles then work unchanged.

### internal/agent/tools/edit.go

- rule: merge
- why: Star answers a denied edit in Plan Mode with the plan wording and
  keeps the hook's reason; upstream moved the response metadata into the
  constructor.
- how: keep Star's `SessionMode(sessionID) == permission.ModePlan` branch
  (metadata still attached with `fantasy.WithResponseMetadata`) and call
  `NewPermissionDeniedResponse(edit.ctx, EditResponseMetadata{...})`
  otherwise, so the hook reason and the metadata both survive.

### internal/agent/tools/multiedit.go

- rule: merge
- why: Same as `edit.go`, without a Plan Mode branch.
- how: `NewPermissionDeniedResponse(edit.ctx, MultiEditResponseMetadata{...})`.

### internal/agent/tools/write.go

- rule: merge
- why: Same as `edit.go`, without a Plan Mode branch.
- how: `NewPermissionDeniedResponse(ctx, WriteResponseMetadata{...})`.

### internal/db/connect.go

- rule: merge
- why: Star records a migration error on the connection and starts anyway,
  because the launcher owns the terminal at that point; upstream added
  `reconcileRedatedMigrations` before `goose.Up`.
- how: keep Star's `migrationErr` and its pool entry, and run `initGoose`,
  then `reconcileRedatedMigrations`, then
  `goose.Up(conn, "migrations", goose.WithAllowMissing())` in one `if/else if`
  chain, so a failure is still recorded and never fatal.

### internal/app/coder_agent_init_test.go

- rule: merge
- why: The fake coordinator must satisfy the merged interface.
- how: keep Star's methods and take upstream's signatures, such as the
  three-argument `Summarize`.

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
  `Summarize` with a model) and keep Star's yeehaw and named-mode fields.

### internal/proto/proto.go

- rule: take-upstream
- why: The JSON tags are upstream's wire format.

### internal/server/*

- rule: merge
- why: Star owns this package. Test fakes must implement the merged
  coordinator interface.

### internal/shell/background.go

- rule: merge
- why: Star adds `KillContext` and the bounded wait; upstream adds `JobScope`
  and keeps a signalled job tracked until its process really exits.
- how: keep both. `Kill` takes a context and calls `KillContext`. The
  unconfirmed-exit error is exactly `kill signal sent, process may still be
  exiting`, with no id and no reason. A job that did not confirm exit stays
  tracked and counts against the total cap until it exits.

### internal/workspace/client_workspace.go

- rule: merge
- why: The workspace interface grows on both sides: main adds session status
  and queue counters, upstream renames agent-info accessors.
- how: keep main's newer methods and add the upstream accessors
  (`AgentStatus`, `AgentSessionStatus`, `AgentRunningBackgroundJobs`,
  `ShouldOnboard`, `SetSessionModel`) on top of the client. Keep both the
  `search` and `redact` imports in `app_workspace.go`.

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

### internal/cmd/logout.go

- rule: merge, upstream structure
- why: upstream made logout open the workspace itself, so it works in local
  mode and never starts a server just to remove credentials
  (`TestLogout_LocalModeStartsNoServer`). Star's GenLabs sign-out needs no
  workspace at all.
- how: keep upstream's `setupWorkspaceWithProgressBar` flow and the
  `workspace.Workspace` helpers; keep main's `isDecaPlatform` early return and
  `confirmLogoutDeca`. Do not route the other providers through
  `connectToServer`.

### internal/cmd/run.go

- rule: merge
- why: Star adds `--yeehaw` and the client/server split; upstream changes the
  config store and session lookup.
- how: keep main's run flow and use `clientServerMode`, `setupLocalWorkspace`
  and `resolveSessionID` with the merged signatures.

### internal/cmd/run_stream_test.go

- rule: take-upstream
- why: the merged streaming pipeline uses upstream's `seen` map, and only
  upstream's tests cover its ordering.
- how: keep upstream's tests as written. If a Star test assumed the old
  `read` map, change the implementation not the test.

### internal/cmd/plugin.go

- rule: take-upstream
- why: Upstream's GitHub plugin command replaced Star's local plugin install.
  On a modify/delete conflict the file stays: upstream's command is the one
  that is left.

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

### internal/ui/chat/*

- rule: merge
- why: Star keeps its own look for headers, errors and job calls; upstream
  streams tool output while the tool runs.
- how: take upstream's live-output path (`SetLiveOutput`,
  `toolLiveOutputContent`) and keep Star's header text, countdown and
  collapsed error rows. A finished bash result stays visible when collapsed.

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
