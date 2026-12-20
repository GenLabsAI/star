# Desktop answers a waiting cloud question (issue #52)

This proof runs the real Star Desktop Electron app against the real
GenlabsAPI routes on a local server, with a real connected runner WebSocket
from the GenLabsAI ACP harness. A cloud run asks a question, the Desktop app
shows the waiting question, the owner clicks an answer option, and the run
continues and posts the reply in the thread.

No request went to `api.genlabs.dev`. No live account or production secret
was used. The API, model, proxy, runner and Electron processes were started
with `env -i` (Electron with an explicit environment that omits secrets), so
`DECA_API_KEY`, `GITHUB_TOKEN`, `HF_TOKEN` and the other production secrets
were unset. Only local `@local.test` accounts were created.

## What ran

- **GenlabsAPI:** local checkout of `GenlabsAPI` `main` `69a65b8` at
  `/tmp/GenlabsAPI`, using the real route blueprints and local Postgres
  (`pgserver`), on `127.0.0.1:18000`. The test member is
  `member@local.test` in local team `Acme`; the thread is `Fix login timeout`
  in `github.com/acme/app`.
- **GitHub dispatch stub:** a local HTTPS CONNECT proxy on `127.0.0.1:18899`
  answers only the real workflow-dispatch request from local GenlabsAPI and
  records its inputs. It is not a runner.
- **Runner channel:** real GenlabsAPI terminal relay WebSocket,
  `POST .../prompt` workflow dispatch, runner attach, `acp_init` /
  `initialize` / `session/new` handshake, and hub `ask` / answer transport.
  The runner process is the real
  `GenLabsAI/opencode-action-harness` ACP bridge (`acp_bridge.py` from
  branch `cloud-acp` at `c5ba9f7`) launched through the real `acp_launch.py`
  and `acp_questions.py` from harness `main` (`cae2f84`). The ask tool hook
  is the real plaintext hook from `main`.
- **Local model endpoint:** `scripts/model_server.py` on
  `127.0.0.1:18970`, serving the same OpenAI-compatible
  `POST /deca/v1/chat/completions` route GenlabsAPI uses locally. It returns
  an SSE tool call to `ask` with the question
  `"Should the fix also cover the refresh route?"` and options, then after
  the tool result returns the final reply.
- **Star Desktop:** `getpaseo/paseo` `6d9c2f71` with `patches/0001` through
  `patches/0022` applied, built with `build:app-deps`, `build:server`,
  `PASEO_WEB_PLATFORM=electron npx expo export --platform web`, and
  `build:main --workspace=@getpaseo/desktop`. Electron was launched by
  Playwright against `http://127.0.0.1:8081` (the built app) with
  `DECA_AGENT_API_BASE_URL=http://127.0.0.1:18000` and the local member
  session.

### Runner bridge note

The public pre-seal `acp_bridge.py` from `cloud-acp` does not read relay
frames while `call_model` is running, so an owner answer sent by the hub
could not reach the real `acp_questions` hook, and it ignored the prompt in
`session/prompt`. The current production bridge is sealed with `SEAL_KEY`,
which is not available in this workspace.

The local copy of the real bridge therefore has a small receive fix: it
reads the prompt from `session/prompt` and pumps incoming relay frames
while the model call runs (`logs/runner_bridge.patch`). No stub or fake
runner was used. The relay, hub, question storage, answer delivery, harness
launcher, ask hook, and model route are the real pieces.

## What was done in the app

1. `member@local.test` opened Teams, then `Fix login timeout`.
2. Sent the prompt `Fix the login timeout and add a regression test.`
   Desktop called the real `POST /deca/v1/threads/.../prompt`.
3. Local GenlabsAPI dispatched the workflow, the real runner attached and
   completed the handshake, and the real `ask` hook sent the question. The
   Desktop app showed the waiting box and both answer buttons.
4. Clicked `Yes, cover refresh too`. Desktop called the real
   `POST /deca/v1/threads/.../answer`.
5. The hub sent the answer to the runner; the model endpoint received the
   tool result and returned the final text; the app showed the reply and
   removed the waiting box.

## Screens

| File | What it shows |
| --- | --- |
| `png/01-teams-list.png` | Member Teams list with `Team threads: [team-public] Fix login timeout`. |
| `png/02-thread-open.png` | The opened thread with existing messages and prompt box. |
| `png/03-prompt-sent.png` | After sending the prompt from Desktop. |
| `png/04-waiting-question.png` | The waiting box: `A run is waiting on a person`, the question, and `Yes, cover refresh too` / `No, keep it small`. |
| `png/05-answered.png` | After clicking the option: the waiting box is gone and the assistant reply is in the thread. |

## Logs

| File | What it shows |
| --- | --- |
| `logs/api-requests.log` | Local GenlabsAPI request lines: runner attached, `POST .../prompt`, `GET .../question`, `POST .../answer`, and thread polling. |
| `logs/dispatch-proxy.log` | Local GitHub dispatch request from GenlabsAPI. |
| `logs/dispatch-inputs.redacted.json` | Workflow inputs with the local session token and local model key redacted. |
| `logs/runner.log` | Real harness launcher output: ask hook installed, relay connected, config, initialize, session/new, `session/prompt`, `acp questions: ask ... waited 1.5s`, streamed reply, usage and end turn. |
| `logs/model-requests.log` | Local model endpoint: first call returns the `ask` tool call; second call has the tool result with `Yes, cover refresh too` and returns the reply. |
| `logs/config-client.log` | The `acp_init`, `initialize`, `session/new` handshake and the `ask` frame seen by the relay viewer. |
| `logs/electron-capture.txt` | Electron body text and assertions: question shown, options count, reply present, question gone. |
| `logs/runner_bridge.patch` | The local receive fix on the real pre-seal bridge copy. |

## Checks

- `go build ./...` — passed
- `go vet ./...` — passed
- `GOOS=windows go build ./...` — passed
- Paseo server test `packages/server`: `vitest run src/server/star-threads/star-teams.test.ts` — 8 passed
- Paseo app test `packages/app`: `vitest run src/teams/star-teams.test.ts` — 10 passed
- Desktop typecheck: `npm run typecheck --workspace=@getpaseo/desktop` — passed
- Desktop build: `npm run build:main --workspace=@getpaseo/desktop` — passed
- Desktop web export and `build:app-deps` / `build:server` completed before the run.

## Not checked

- The live `api.genlabs.dev` service, live accounts and production secrets.
- The sealed production harness bridge, because `SEAL_KEY` is unavailable;
  the local run uses the public pre-seal bridge with the receive fix noted
  above.
- The packaged Desktop installer and auto-update feed.
