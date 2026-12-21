# Watchtower desktop proof (#48)

Real screenshots and logs from the Watchtower screen in the built Star Desktop
web UI, served by the Star daemon (`stard daemon run`) with patch
`0024-watchtower-screen.patch` applied. No fixture data is injected into the
React app: the screen reads the daemon's `watchtower` action, which relays the
real Go command `star watchtower --json --watch`.

## What is shown

- `png/light-overview.png` and `png/dark-overview.png`: both waiting cards on
  the first screen, with state counts, live badge, and the canvas indicator
  `canvas 1/3` (board 1584 px wide inside a 672 px canvas).
- `png/light-waiting-expanded.png` and `png/dark-waiting-expanded.png`: the
  waiting card expanded to show the question, choices and typed answer field.
- `png/light-panned-right.png` and `png/dark-panned-right.png`: the same
  canvas after panning right, showing cards spread beyond one screen
  (`canvas 2/3`).
- `png/light-answered.png`: after clicking the `Yes, cover refresh too` choice
  on the waiting card. The notice bar says the answer was sent, counts change
  from 2 waiting / 4 done to 1 waiting / 5 done, and the card leaves the
  waiting state.
- `png/light-session-open.png`: after pressing `Open` on a card. The canvas is
  replaced by the normal team thread chat view at
  `/teams/thread/yours/thread-run-notes`.

## Evidence logs

- `logs/star-watchtower-snapshot.json`: a real snapshot line from
  `/tmp/star watchtower --json --watch` against the same fake account API.
  It has 14 sessions with prompts, recent lines, helpers (`tests:done`,
  `review:running`), and the cloud pending question.
- `logs/fake-api-answer-excerpt.log`: the fake account API received the
  inline answer:
  `POST /deca/v1/threads/thread-wait-refresh/answer` with
  `{"question_id":"q-wt-refresh","answer":"yes","option_id":"yes","action":"accept"}`.
- `scripts/fake_api.mjs`: the local stand-in for the GenlabsAPI account routes
  (`/deca/v1/threads`, `/runs`, thread detail, hub `/state`, `/question`,
  `/answer`). It is only the test server; the app and Go code are unchanged
  in their data source.

## What was run

- Go: `go test ./internal/watchtower -count=1` and
  `go build -o /tmp/star .` (then `./internal/cmd` and `./internal/cloud`
  builds). The binary used for the proof was built from this branch.
- App and daemon: `npm run build:server`, `npm run build:daemon-web-ui`,
  `npm run typecheck --workspace=@getpaseo/app`,
  `npm run typecheck --workspace=@getpaseo/server`, and focused vitest runs
  for `watchtower.test.ts` (7 tests), `star-watchtower.test.ts` (2 tests) and
  `star-teams.test.ts` (8 tests), all passing.
- Browser proof: the cloud full browser opened the daemon web UI on the chat
  preview port, connected to the daemon as a direct host, and drove the real
  screen with DOM clicks. Theme was switched through the app's own
  `@paseo:app-settings` storage (`theme: "dark"`).

## What was not run

- A full Electron desktop build and live Electron window: this environment has
  no display server and no Chromium system libraries, so Electron was neither
  built nor launched. The proof uses the same built app bundle (`dist` exported
  by `build:daemon-web-ui`) served by the daemon in the web UI. The Electron
  shell, native menu and installer are unchanged and unverified here.
- Real GenlabsAPI calls: the proof uses the local fake account API on
  `127.0.0.1:4780` through `DECA_AGENT_API_BASE_URL`, because no live account
  credential was used in this environment.

## Layout choices made

- Waiting cards are big cards centered on the first screen (two side by side
  when they fit), not on the whole board, so questions are visible before
  panning.
- Running cards are tiny cards at the left/right edges with one-line result;
  done, failed and stopped cards are small cards lower on the board with
  helpers, project, machine and model.
- Finished unread cards use a small dot when the card is narrow and the full
  `unread` pill when wide; card age uses a short form on narrow cards.
- Canvas panning uses drag or the floating arrow buttons; the footer shows
  `canvas page/pages ↔ · page/pages ↕` only when the board is larger than the
  visible canvas.
- Opening a session with a `thread_id` goes to the existing team thread chat
  view; a local session with an `agent_id` goes to the normal agent chat view;
  otherwise a short notice is shown.
