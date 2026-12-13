# Desktop exact fork (patch 0019)

Star Desktop is the pinned Paseo app (`6d9c2f71`, v0.20.2) plus the patches in
`patches/`. Upstream's **Fork** action copies a *summary* of the chat into a new
draft. This patch makes it copy the conversation exactly for providers that can
do it — Star itself.

## What the patch changes

| File | Change |
| --- | --- |
| `packages/server/src/server/agent/providers/acp-agent.ts` | `ACPAgentSession.forkSession(cwd)` calls the ACP `session/fork` method when the agent advertises `sessionCapabilities.fork`, and returns the new provider session id. |
| `packages/server/src/server/agent/agent-sdk-types.ts` | `AgentSession` gets an optional `forkSession?(cwd)`. Providers without it keep their old behaviour. |
| `packages/protocol/src/messages.ts` | New `agent.fork_exact.request` / `agent.fork_exact.response` messages, and a host feature flag `features.agentExactFork`. |
| `packages/server/src/server/authorization/operation-permissions.ts` | The two new messages need `workspace.write`. |
| `packages/server/src/server/session.ts` | `handleAgentExactForkRequest`: fork the provider session, import the copy as a new agent in the same workspace, and answer with that agent. A provider with no `forkSession` answers `unsupported: true`; that is not an error. |
| `packages/client/src/daemon-client-core.ts` | `forkAgentExactly(agentId)` sends the request and returns `{agentId, agent, unsupported}`. |
| `packages/server/src/server/websocket-server.ts` | Advertises `agentExactFork: true`. |
| `packages/app/src/hooks/use-fork-agent.ts` | When the feature is on and the user picks **Fork in new tab**, it asks for the exact copy and opens the new agent. If the daemon answers `unsupported`, it keeps today's summarised draft. |

## What it depends on

- **Star's ACP agent must answer `session/fork`** and advertise
  `agentCapabilities.sessionCapabilities.fork`. This branch adds both. The
  Go ACP library pinned in `go.mod` (v0.6.3) has no fork method, and the
  versions that do also replace session model selection, so the fork call is
  answered by a small bridge in `internal/acp/fork_bridge.go`: it answers
  `session/fork`, adds the capability to the initialize response, and passes
  every other message through untouched. Without the capability the daemon
  keeps the summarised draft, so an older Star still works.
- The desktop's ACP library (`@agentclientprotocol/sdk` 0.17.1, already in
  v0.20.2) has `unstable_forkSession`, so no dependency bump is needed.

## What is exact and what is not

- **Fork in new tab**: an exact copy. The new agent's timeline is replayed from
  Star's own copied session (`session/load`), so it has the same messages, the
  same tool calls and its own title.
- **Fork in new workspace**: still the summarised draft. The copy has to live in
  the new checkout, and the draft path is what sets that up. Making this exact
  needs the daemon to import the fork into a newly provisioned workspace; it is
  not part of this patch.
- Providers that cannot fork (Claude, Codex without a fork call, and so on) keep
  the summarised draft. The terminal's exact fork and the desktop's exact fork
  are the same Star session copy, so both look the same.

## Not verified here

The desktop app was **not** built and **not** run: this machine has no
`node_modules` for the Paseo monorepo and the Electron build is not part of this
work. The patch was checked only as follows:

- all 19 patches apply in order to a clean `6d9c2f71` checkout with
  `git apply`, no fuzz;
- the eight changed TypeScript files parse without syntax errors
  (`tsc --noEmit --noResolve`).

Type errors from unresolved imports cannot be judged this way, so the first real
build may still need small fixes. The wiring follows the existing import path
(`import_agent_request` → `importProviderSession` → `session/load`), which is the
same path the Import Session sheet uses today.

## Apply

```sh
git clone https://github.com/getpaseo/paseo.git paseo
cd paseo
git checkout 6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6
for p in ../star/patches/00*.patch; do git apply "$p"; done
```
