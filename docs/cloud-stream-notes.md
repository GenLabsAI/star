# Cloud stream notes

These notes walk through the four files in `internal/cloud` that implement
cloud streaming. Together they let the cloud package drive a Star turn
through the Deca Agent Jobs API and translate the cloud agent's ACP frames
into local message-store writes, so a cloud turn looks identical to a local
one in the TUI.

**internal/cloud/client.go** defines `Client`, the HTTP+websocket face of the
jobs API rooted at `/deca-agents/v1/jobs` and `/deca/v1/...`. Credentials
always come from the environment (`DECA_AGENT_API_BASE_URL`,
`DECA_API_KEY`, `DECA_AGENT_WORKER_TOKEN`) so secrets never land in files or
logs. `CreateACPSession` posts to `/deca/v1/cloud/acp/session` with Star's
chat id as the workflow's state key, which makes the runner's stashed state
keyed by chat, not by turn; `DeleteSession` tears one down, and
`WatchTerminal`/`RunACPSession` cover the simpler PTY and prompt-only paths.
The `rpcMsg` envelope carries `Seq`/`Epoch` for replay ordering plus relay
control frame types.

**internal/cloud/runner.go** owns the turn itself. `RunCloudSession` stores
the user message, creates or reuses the ACP session, runs the relay leg,
links any unclaimed images, finalizes the assistant message with a terminal
reason, and publishes the `RunComplete` event. `relayTurn` is the heart: it
dials the relay websocket, and on every drop it reconnects with exponential
backoff (500ms doubling to an 8s cap, up to 16 failures). Each frame is
stamped with a sequence number by the bridge; a rejoining connection sends
`acp_resume` with the last applied sequence, so the transcript continues
exactly where it stopped, with gaps recorded by `cloudTurn.noteGap`.
`RunOptionsFromEnv` builds configuration, `AgentHookScripts` ships the
project's `.agents/setup`/`.agents/resume` lifecycle hooks (with a SHA-256
setup hash that keys the snapshot cache), and `reportUsage` prices the turn
via local pricing or the gateway.

**internal/cloud/stream.go** frames one relay connection: the `relayStream` type built by `newRelayStream`
starts a reader goroutine that strips the PTY-style type byte (0x00 data,
0x02 exit) and a ping loop that sends 0x03 every 500ms so the relay's idle
timeout never fires while the model thinks. `next` returns the next frame
or `errRunnerNotReady` on an optional timeout. `pauseRemote` fires
`session/cancel` plus `acp_pause` on a fresh deadline when the user
pauses, so the runner stops and idles down to a snapshot instead of
running on.

**internal/cloud/pricing.go** defines `Usage` and `Pricing` (USD per
million tokens). `ModelPricing` best-effort fetches published prices from
the gateway's `/models` endpoint and caches them per model, so a long
turn asks once. `usageFromResult` reads the ACP prompt result's usage block
in either camelCase or snake_case, feeding the local token and cost meter.
