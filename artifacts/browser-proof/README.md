# Browser tool proof

Two recordings, one tool:

1. **Local** — the agent, asked in the Star TUI to verify a login flow, drives
   a real Chromium through Star's own `browser` tool.
2. **Cloud/ACP** — an agent whose tools come from an ACP agent instead of
   Star's coordinator (the shape of a cloud turn) drives the same browser
   through an MCP server Star forwards in `session/new`, and the screenshot
   comes back into the transcript.

The second one is what makes the tool reachable in a cloud session, which is
the place it was built for.

| | Local proof | Cloud/ACP proof |
| --- | --- | --- |
| Recording | [`browser-proof.gif`](browser-proof.gif) (22 s) | [`cloud-browser-proof.gif`](cloud-browser-proof.gif) (~12 s) |
| Source cast | [`browser-proof.cast`](browser-proof.cast) | [`cloud-proof.cast`](cloud-proof.cast) |
| Tool calls | [`tool-calls.txt`](tool-calls.txt) | [`cloud-tool-calls.txt`](cloud-tool-calls.txt) |
| Screenshot the tool returned | [`signed-in-dashboard.png`](signed-in-dashboard.png) | [`cloud-signed-in-dashboard.png`](cloud-signed-in-dashboard.png) |
| Harness | [`harness/`](harness/) | [`harness/`](harness/), plus `acp-agent.py` and `mock-cloud.py` |

## Route chosen for cloud turns, and why

**Forwarded MCP, not a harness-side registration.**

A local turn gets its tools from Star's coordinator, so `browser` is there. A
cloud turn does not: `RunCloudSession` opens an ACP session against the harness
bridge, and the bridge assembles its own tool set. Star's only hand-off into
that tool set is the MCP server list it already sends in ACP `session/new` —
`internal/cloud/runner.go` serialises `opts.MCPServers` for every cloud turn,
and `internal/workspace/app_workspace_cloud.go` is where that list is built
from the session's config.

The bridge command Star already drives, `agent-browser`, is itself an MCP
server (`agent-browser mcp --tools core`): 33 tools spanning open, snapshot
with refs, click, fill, type, press, select, scroll, four wait variants,
screenshot, get, back/forward/reload, tabs and close. So the change is one new
MCP entry:

```go
cloud.MCPServer{
    Name:    "browser",
    Type:    "stdio",
    Command: "agent-browser",
    Args:    []string{"mcp", "--tools", "core"},
}
```

Why this route and not a harness registration:

- **No change to the sealed contract.** The entry travels in a frame ACP
  already defines; `runner.go` needed no edit, and nothing new is asked of the
  bridge's wire format.
- **Same browser, same semantics.** Star's local tool is a thin argv wrapper
  over those same verbs, so both paths share one implementation, one Chrome
  daemon and the same `snapshot → ref → act` loop.
- **Nothing new for a user to type.** No `star` subcommand: the entry is
  assembled inside a cloud turn and disappears with it. A user who configures
  their own MCP server named `browser` keeps theirs.

The cost of the route is tool *shape*: the cloud agent sees MCP-native tools
(`agent_browser_open`, `agent_browser_snapshot`, …) rather than Star's single
action-parameterised `browser` tool. The verbs, the refs and the snapshot
semantics are identical; the naming and argument layout are not. The `core`
profile also drops `upload` (present in Star's local tool; `--tools all` has it
among 161 tools, which is too much context to spend by default) and splits
`wait` into one tool per condition.

## What the cloud recording shows

Star runs in its normal TUI. `/cloud on` turns cloud mode on, then one prompt:

> Verify the login flow at http://127.0.0.1:8971/login end to end with the
> browser, then show me a screenshot of the signed-in page.

On the other side of the relay, an ACP agent receives `session/new` with
`mcpServers` (recorded verbatim in
[`session-new-mcp-servers.json`](session-new-mcp-servers.json)), spawns
`agent-browser mcp --tools core`, and calls it:

| Step | MCP tool | Result |
| --- | --- | --- |
| 1 | `agent_browser_open` | `Acme Console` |
| 2 | `agent_browser_snapshot` | refs `e1`–`e4` for heading, two textboxes, button |
| 3 | `agent_browser_fill` | `@e2` ← `ada@example.com` (ref taken from step 2) |
| 4 | `agent_browser_fill` | `@e3` ← password |
| 5 | `agent_browser_click` | `@e4`, the submit button |
| 6 | `agent_browser_wait_for_text` | `Signed in` |
| 7 | `agent_browser_get_url` | `http://127.0.0.1:8971/dashboard` |
| 8 | `agent_browser_screenshot` | the PNG (13 kB) in the tool result |

Star renders the eight calls as tool rows, saves the image to
`<data>/cloud-images/<session>/image-1.png`, and links it in the transcript
(`signed-in dashboard`). The last frame of the recording shows exactly that,
with `CLOUD` in the status bar. [`cloud-tool-calls.txt`](cloud-tool-calls.txt)
is that transcript read back from `crush.db`, and
[`cloud-agent-log.txt`](cloud-agent-log.txt) is what crossed the relay.

## What the cloud proof proves

1. The forwarded-MCP route carries the browser: Star's real cloud code path
   (`AgentRunCloud` → `cloudMCPServers` → `RunCloudSession` → relay) sends the
   entry, unmodified, over the ACP wire. `session-new-mcp-servers.json` is the
   array the agent received.
2. An ACP agent that attaches forwarded MCP servers gets the full tool surface
   and can drive a real browser with it: real navigation, real form input, real
   click, real wait on rendered text.
3. The screenshot comes back **into the conversation** through the ACP image
   path Star already has: MCP image block → ACP tool-call content → saved by
   `internal/cloud/images.go` → linked in the assistant message.
4. The refs are real: the agent read `@e2`/`@e3`/`@e4` out of the snapshot it
   took, and the click would have failed with `Unknown ref` had they been
   stale (the first attempt did exactly that, which is how the ref-parsing
   loop got written).

## What the cloud proof does not prove

- **No orb was involved.** There are no `DECA_API_KEY` / `DECA_SESSION_ID`
  credentials in this environment, so no real cloud session could be opened.
  The leg that *would* be used was driven locally instead: the real TUI, the
  real `internal/cloud` client, the real ACP framing, and a mock of the GenLabs
  session endpoint and relay in place of the network. The orb leg is
  **unproven**.
- **The harness bridge is replaced.** `acp-agent.py` is my own ACP agent. It
  follows the spec (attach `mcpServers`, call their tools) but it is not
  `acp_bridge.py`, and I could not read that file to check what the real bridge
  does with forwarded servers (`raw.githubusercontent.com/GenLabsAI/
  opencode-action-harness/main/acp_bridge.py` returns 404 here). Whether the
  real bridge attaches forwarded MCP servers is the open question, and it is
  the one thing this recording cannot answer.
- **The steps are scripted.** No model credential either, so the agent does not
  decide anything; `acp-agent.py` plays the same role `scripted-model.py` plays
  for the local proof. Everything below the agent is real; the agent's judgment
  is not being demonstrated.
- **`upload` is not in the forwarded surface.** See the route section.
- **The CLI's presence on the orb is unverified.** `docs/orbs.md` item 6 says
  the orb image has browsers, not that it has the `agent-browser` CLI. If the
  image lacks it, the MCP server fails to start and the cloud agent sees a
  broken server rather than a browser tool.

## What still needs the harness repo

Two things, both small and specific:

1. **Attach forwarded MCP servers in `acp_bridge.py`.** On `session/new`, spawn
   each `mcpServers` entry of type `stdio` (command + args + env), run the MCP
   handshake, and merge its `tools/list` into the tool list the model is given;
   route `tools/call` back to that server and stream the result as
   `tool_call` / `tool_call_update` frames. If the bridge already does this,
   nothing changes on Star's side — the entry is already on the wire.
2. **Put the CLI in the orb image.** `Dockerfile.agent` already installs
   headless browsers; it also needs `npm i -g agent-browser` (and
   `agent-browser install` for its Chrome build) so `agent-browser` is on the
   `PATH` of the process the bridge spawns.

If (1) turns out to be a problem the ACP shape cannot express, the fallback is
a harness-side registration of a `browser` tool — but nothing so far suggests
that is needed, and it would duplicate a tool agent-browser already serves.

## What is still open on Star's side

- **`upload` in the forwarded profile.** `--tools all` restores it, at the cost
  of 161 tools. A middle profile, or accepting the gap, is a judgement call.
- **Tool naming in the cloud transcript.** The rows read `Agent_browser_open`
  because the MCP tool name is what the bridge reports; Star's `browser`
  renderer keys off the tool name, so the dedicated renderer does not apply to
  cloud rows. Cosmetic, and it would be resolved by (1) mapping the forwarded
  tool back to a Star name in `_meta`.
- **One browser per cloud session.** The entry pins `AGENT_BROWSER_SESSION` by
  default, so two cloud sessions on one machine share a browser unless the
  bridge passes a per-session value. In an orb (one chat per machine) this does
  not bite.

## The local proof

The agent, asked in the Star TUI to verify a login flow, drives a real
Chromium: it navigates, reads the page, fills the form, submits, waits for the
signed-in page, and captures a screenshot that comes back into the
conversation.

### What the recording shows

The prompt typed into the normal composer:

> Use the browser to verify the login flow at http://127.0.0.1:8799/login
> works end to end, then show me a screenshot of the signed-in page.

Then, in one turn:

| Step | Tool call | Against |
| --- | --- | --- |
| 1 | `browser navigate` | `http://127.0.0.1:8799/login` |
| 2 | `browser snapshot` | the login form, read as refs |
| 3 | `browser fill` | the email field |
| 4 | `browser fill` | the password field |
| 5 | `browser click` | the submit button |
| 6 | `browser wait` | text `Signed in` |
| 7 | `browser screenshot` | the signed-in dashboard |

The last frame of the recording is the transcript rather than Star's exit
banner: seven `Browser` rows, the selected row expanded to show
`Screenshot saved: …/browser/<session>/shot-….png`, and the agent's closing
sentence.

The login is a real authenticated flow, not a page that always says
"signed in": `harness/demo-app.mjs` accepts a `POST /login`, checks the
credentials, sets an `HttpOnly` session cookie, redirects to `/dashboard`,
and `/dashboard` answers `302 /login` without that cookie. The captured PNG
shows the dashboard with the account email, so the browser really submitted
the form and followed the redirect.

### What the local proof proves

1. The `browser` tool is in Star's tool set and the agent calls it inside the
   normal turn loop — no new `star` subcommand, nothing outside the TUI.
2. The tool drives a real browser through the machine's installed
   `agent-browser` CLI: real navigation, real form input, real click, real
   wait on rendered text.
3. A screenshot comes back **into the conversation**: the bytes are returned
   to the model as an image content block (so the next model step can look at
   the pixels) and the saved path is returned in the tool result, which the
   TUI renders.
4. The flow is verified against user-visible text (`Signed in`) and a
   post-redirect screenshot, not a 200 from the server.

### What the local proof does not prove

- **It is not a cloud-orb run.** This environment has no `DECA_API_KEY` or
  `DECA_SESSION_ID` (`api.genlabs.dev` answers `401`), so the agent ran on
  this Linux VM and the browser ran here too. The cloud/ACP recording above
  covers the tool-forwarding half of that gap; the orb itself is still
  unproven.
- **The model is scripted.** There is no LLM credential here either, so
  `harness/scripted-model.py` answers `POST /v1/responses` with a fixed
  sequence of `browser` calls. Everything below the model is real; the model's
  judgment is not what is being demonstrated.
- **Chrome needed `--no-sandbox` in this container** (no user namespaces).
  That is a property of this VM, not of the orb image, and it is passed
  through `AGENT_BROWSER_ARGS` rather than baked into the tool.

## Decisions

**Bridge, not a second browser.** The tool shells out to `agent-browser`
instead of embedding a CDP client or Playwright, because the orb image already
installs a browser and a driver. One implementation on the machine, and the
same code works wherever the agent runs. `internal/browser` builds the argv,
scopes a browser session per Star session, and normalises errors so the model
sees *why* a click failed (hidden, covered, stale ref) instead of `exit 1`.
That bridge being an MCP server too is what made the cloud route cheap.

**One native tool, action-parameterised.** `browser` with an `action` enum
(`navigate`, `snapshot`, `click`, `type`, `fill`, `press`, `select`, `scroll`,
`upload`, `wait`, `screenshot`, `get`, `back`, `forward`, `reload`, `close`)
follows Star's `fetch`/`download` conventions: typed params with
`description` tags, a `.md` description, a permission request (read-only
`snapshot`/`get`/`close` excepted), and a dedicated TUI renderer. The
snapshot→ref→act loop is the same shape Amp's browser bridge and Claude's
browser toolset expose, because element refs are what make a page addressable
without inventing selectors.

**Screenshots go two places at once.** The PNG is written under
`<data dir>/browser/<session>/` (durable, per session, so the link in the
transcript keeps working) and returned as an image block to the model. The
result text names the path, which is what the TUI shows; a terminal cannot
draw the picture inline, so the model gets the pixels and the user gets the
file. The cloud path mirrors this: the picture lands in
`cloud-images/<session>/` and the transcript links it.

**Preview hosting meets at the URL.** `navigate` takes an absolute URL and
passes it through unchanged, so whatever the preview work prints can be handed
to `browser navigate` verbatim. Inside the machine a listening port is
`http://127.0.0.1:<port>/`, because the browser runs on the same machine as
the server. Nothing here imports or edits that area.

**Upstream footprint.** New code lives in `internal/browser/`,
`internal/agent/tools/browser.go` + `browser.md`, and
`internal/ui/chat/browser.go`. The only edits to existing files are three
one-line registrations (coordinator tool list, built-in tool names, TUI
renderer switch), plus — for the cloud half — one function in
`internal/workspace/app_workspace_cloud.go` that appends the MCP entry to the
forwarded list. `docs/orbs.md`, `internal/cloud/runner.go`,
`internal/preview/` and `internal/handoff` are untouched.

## Reproduce it

Local:

```sh
# needs: go, node, python3, agent-browser + Chrome, and agg for the GIF
STAR_CORE=/path/to/star-core artifacts/browser-proof/harness/run-proof.sh
```

Cloud/ACP:

```sh
# needs: node, python3 with aiohttp + websockets, the agent-browser CLI with
# Chrome, and agg for the GIF. No model and no cloud credentials.
PYTHON=/path/to/python-with-aiohttp \
STAR_CORE=/path/to/star-core artifacts/browser-proof/harness/run-cloud-proof.sh
```

`run-cloud-proof.sh` starts the demo app and `mock-cloud.py` (session-create
endpoint + relay), writes an isolated `crush.json`, points `DECA_*` at the
mock, and runs `record-cloud.py`: it types `/cloud on`, dismisses the command
palette it leaves open, types the prompt, waits for the agent's closing line,
then focuses the chat and expands the tool group before ending the cast. It
never writes frames: the recording is the UI's own byte stream on a pty.
