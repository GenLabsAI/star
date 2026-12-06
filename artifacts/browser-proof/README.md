# Browser tool proof

The agent, asked in the Star TUI to verify a login flow, drives a real
Chromium: it navigates, reads the page, fills the form, submits, waits for
the signed-in page, and captures a screenshot that comes back into the
conversation.

- **Recording:** [`browser-proof.gif`](browser-proof.gif) (22 s, 1703x1000)
- **Source cast:** [`browser-proof.cast`](browser-proof.cast) (asciicast v2)
- **The screenshot the tool captured:** [`signed-in-dashboard.png`](signed-in-dashboard.png)
- **Calls and results:** [`tool-calls.txt`](tool-calls.txt), read back from
  Star's message store after the run
- **Harness:** [`harness/`](harness/) — the demo app, the scripted model, the
  recorder, and `run-proof.sh`

## What the recording shows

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

## What this proves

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

## What this does not prove

- **It is not a cloud-orb run.** This environment has no `DECA_API_KEY` or
  `DECA_SESSION_ID` (`api.genlabs.dev` answers `401`), so the agent ran on
  this Linux VM and the browser ran here too. The tool is built to run
  wherever the agent runs, and the orb image already ships `agent-browser`
  (`docs/orbs.md` item 6), but nobody has yet watched it run inside an orb
  and that is the one gap this recording leaves.
- **The model is scripted.** There is no LLM credential here either, so
  `harness/scripted-model.py` answers `POST /v1/responses` with a fixed
  sequence of `browser` calls. Everything below the model is real; the model's
  judgment is not what is being demonstrated.
- **The cloud ACP path does not get this tool yet.** In an ACP cloud turn the
  agent is the harness's, and its tools come from the sealed bridge, not from
  Star's coordinator. Exposing the browser there needs either a harness-side
  registration or an MCP entry (the forwarded-MCP path in `internal/cloud`
  would carry a stdio server); neither is done here.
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
file. The recording includes both: the expanded tool result and the PNG.

**Preview hosting meets at the URL.** `navigate` takes an absolute URL and
passes it through unchanged, so whatever the preview work prints can be handed
to `browser navigate` verbatim. Inside the machine a listening port is
`http://127.0.0.1:<port>/`, because the browser runs on the same machine as
the server. Nothing here imports or edits that area.

**Upstream footprint.** New code lives in `internal/browser/`,
`internal/agent/tools/browser.go` + `browser.md`, and
`internal/ui/chat/browser.go`. The only edits to existing files are three
one-line registrations (coordinator tool list, built-in tool names, TUI
renderer switch). `docs/orbs.md` and `internal/cloud/runner.go` are untouched.

## Reproduce it

```sh
# needs: go, node, python3, agent-browser + Chrome, asciinema-free (record.py
# writes the cast itself) and agg for the GIF
STAR_CORE=/path/to/star-core artifacts/browser-proof/harness/run-proof.sh
```

`run-proof.sh` starts the demo app and the scripted model, writes an isolated
`crush.json` (one OpenAI-compatible provider pointing at the scripted model,
`browser` pre-approved so the recording is not a stack of permission dialogs),
runs `record.py`, and renders the GIF with `agg`.

The recorder types the prompt only after the composer is ready, waits for the
agent's closing sentence, then focuses the chat, selects the tool group and
expands it before ending the cast. It never writes frames: the recording is
the UI's own byte stream on a pty.
