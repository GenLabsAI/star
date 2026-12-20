# Watchtower thread answer route proof

This proof shows two things on a real local GenlabsAPI checkout at `9a4e74d38e3c043547b688d62cb702f88a1016be`, with its own local Postgres and local `@local.test` accounts:

1. A thread with an active cloud run asked a question. The owner answered it from the Watchtower card. The card sent `POST /deca/v1/threads/<id>/answer`, the local runner received the answer, and the run finished with state `done`.
2. A second waiting card sent a real answer call after the question was no longer waiting. The local API returned `409` for `POST /deca/v1/threads/<id>/answer`. The screen showed the plain reason: **"Could not send the answer: that question is no longer waiting."**

No live account or `api.genlabs.dev` was used. `DECA_API_KEY` and other production secrets were removed from the environment before the API server and Star were started.

## Code change

Watchtower cards now answer through the thread route whenever the card has a thread ID. That route finds the active run and passes the answer to its runner. The run route stays available for run-only callers. The test for a waiting card that carries an active run ID now checks `/deca/v1/threads/thread-ask/answer`.

## What happened, step by step

### Successful answer

- Thread `e2d13d4c-4f16-460a-8c47-e211f14607c0`, run `1e938523-ad49-4e6d-a57f-048b9a86ad86`.
- The card showed a waiting question and the owner pressed `1` to pick "Yes", then Enter to send.
- API call: `POST /deca/v1/threads/e2d13d4c-4f16-460a-8c47-e211f14607c0/answer` returned `200`.
- Runner log: `answer_received` with option `yes`.
- Server state after: the run state is `done`; the question is answered; the thread event records the owner's answer, "Yes, cover refresh too".
- The card changed to `DONE unread` with the run's closing message.

### Failing answer

- Thread `52249e22-1214-4472-914e-88e8eba19f71`, run `42cf2a5c-d515-43aa-aef2-d344e74695c7`.
- The owner opened the waiting card and its answer form.
- The run was stopped through `POST /deca/v1/threads/52249e22-1214-4472-914e-88e8eba19f71/cancel`, which returned `200`. This ended the waiting question.
- The stale card then sent `POST /deca/v1/threads/52249e22-1214-4472-914e-88e8eba19f71/answer`. The local API returned `409`.
- The screen showed: **"Could not send the answer: that question is no longer waiting."**

## Frames

PNGs are in `png/`; text captures are in `frames/`.

| Frame | What it shows |
| --- | --- |
| `tui-watchtower-thread-01-before-waiting-card` | Waiting card for the thread with an active run |
| `tui-watchtower-thread-02-card-open-form` | Answer form open on the card |
| `tui-watchtower-thread-03-form-option-picked` | Option picked |
| `tui-watchtower-thread-04-right-after-send` | "Sending answer…" |
| `tui-watchtower-thread-05-after-answered` | "Answered …" notice |
| `tui-watchtower-thread-06-run-carried-on` | Run carried on after the answer |
| `tui-watchtower-thread-07-after-run-finished` | Card is `DONE unread` |
| `tui-watchtower-thread-01-failure-before-waiting-card` | Second waiting card before the failing call |
| `tui-watchtower-thread-02-failure-form-open` | Answer form open before the run was stopped |
| `tui-watchtower-thread-03-failure-plain-reason` | Plain-word failure reason after the API's `409` |

## Evidence files

- `evidence/api-answer-calls.log`: local API request lines showing both thread-route answer calls (`200` and `409`).
- `evidence/runner-events.log`: runner log showing `answer_received`.
- `evidence/server-success-thread-after.json`, `evidence/server-success-question-after.json`
- `evidence/server-failure-thread-after.json`, `evidence/server-failure-question-after.json`
- `evidence/seed-success.json`, `evidence/seed-failure.json`

## Checks run on the code

- `go build ./...`
- `go vet ./...`
- `GOOS=windows go build ./...`
- `go test ./internal/ui/dialog -run TestWatchtower -count=1`
- `go test ./internal/watchtower -run 'TestHubViewer|TestRefreshAppliesHub|TestQuestionFromHub' -count=1`

All passed.
