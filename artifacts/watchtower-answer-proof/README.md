# Watchtower answer proof (issue #48)

These screens come from the real `star` binary built from this branch. The
binary ran in a pseudo terminal against a local GenlabsAPI `main`
(`9a4e74d38e3c043547b688d62cb702f88a1016be`) server with its own local
Postgres. Only local test accounts (`@local.test`) were used. Nothing was
sent to `api.genlabs.dev` and no live account was touched.

## What the screens show

| Screen | What you see |
| --- | --- |
| `tui-watchtower-answer-01-before-waiting-card` | The owner opens `/watchtower`. The card `Watchtower answer proof` shows `WAITING ON YOU`, the question `Should the fix also cover the refresh route?`, and `enter to type your answer`. |
| `tui-watchtower-answer-02-card-open-form` | Enter expands the card in place. The form shows the question, the options `Yes, cover refresh too` and `No, keep it small`, and the footer `type your answer, then press enter to send · esc closes the card`. |
| `tui-watchtower-answer-03-form-option-picked` | The first option is picked. |
| `tui-watchtower-answer-04-right-after-send` | Enter sends the answer. The top line shows `Sending answer…`. The answer call is the real `POST /deca/v1/runs/<run_id>/answer` route. This local proof server adds a short 1.5 second delay to the reply so the sending state can be captured. |
| `tui-watchtower-answer-05-after-answered` | The reply shows `Answered Watchtower answer proof: Yes, cover refresh too (recorded as by owner@local.test).` The card changes to `DONE unread`. |
| `tui-watchtower-answer-06-run-carried-on` / `07-after-run-finished` | The run finishes after the answer. The local runner log (`runner-events.log`) shows `answer_received` with `optionId: yes` and then the assistant message `Thanks, I have the answer. Patching the login form and its refresh route now.` The server record (`server-thread-after.json`) has the `question_answer` event and the updated assistant message. |
| `tui-watchtower-answer-02-viewer-read-only-card` | A second local account (`viewer@local.test`, a team viewer) opens `/watchtower`. The same waiting card shows `read-only · you cannot answer`. Pressing enter does not open the answer form. |

## Local backend details

- The local API server registers the real GenlabsAPI `9a4e74d` blueprints
  (`thread_routes`, `cloud_hub_routes`, `terminal_routes`, `memory_routes`,
  `auth_routes`) and the real terminal relay websocket on top of local
  Postgres. Only the schema bootstrap and account seeding are local.
- A prompt on a new thread started a cloud run through the real prompt route
  and the real relay. A local HTTPS stub for the GitHub dispatch and a local
  fake ACP runner stood in for GitHub Actions and the cloud model, the same
  way the earlier teams proof did. The runner asked a permission question;
  the hub stored it on the run; the Watchtower card answered it; the runner
  received the answer and finished the turn.
- The viewer account is a real invited team viewer. The API returned
  `can_answer: false` for that account, and Watchtower showed the card as
  read-only.
- The wrong-account check was also exercised against the local API:
  `GET /deca/v1/threads/<id>/question` as `other@local.test` returned 403.

## Checks run

- `go build ./...`
- `go vet ./...`
- `GOOS=windows go build ./...`
- `go test ./internal/ui/dialog -run TestWatchtower -count=1`
- `go test ./internal/watchtower -run 'TestHubViewer|TestRefreshAppliesHub|TestQuestionFromHub' -count=1`

## What was not proven locally

- The live proof answered through the run route (`/deca/v1/runs/<id>/answer`)
  because the pending question belonged to a run. The thread route
  (`/deca/v1/threads/<id>/answer`) is covered by the dialog unit test, but was
  not separately answered from the TUI against this local server.
- The plain-word failure reason for a failed answer call is covered by the
  dialog unit test (403, 404, 409, timeout, unreachable). Only the read-only
  403 refusal was also seen against the local API.
- No real GitHub Actions runner or real cloud model was used.

## Re-run files

`frames/` holds the captured text frames, `grids/` the per-cell grids, `png/`
the rendered screenshots, and `scripts/` the local proof drivers.
