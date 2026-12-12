# Issue 64 proof: queue a prompt while the agent works

Five frames cut from one colour recording of the real Star binary. The
recording was made with the scripted local model in
`artifacts/queue-proof/` on branch `feat/queue-prompt`; the cast is here
too.

| Frame | What it shows |
| --- | --- |
| `01-three-queued-mid-turn.png` | Turn still running. Three messages were typed and held with `alt+enter`. The pill reads `3 Queued`. |
| `02-queue-list-selected.png` | The open queue list shows all three prompts in order; `>` marks the selected row. |
| `03-queued-removed.png` | After `x`: the selected prompt is gone and the pill reads `2 Queued`. |
| `04-queued-edit-back-in-editor.png` | After `e`: that prompt is gone from the queue and its text is back in the editor. The pill reads `1 Queued`. |
| `05-queued-runs-after.png` | The first turn ended, and the prompt left in the queue ran as its own turn. |

The audit log of model requests in `artifacts/queue-proof/stub-requests.jsonl`
on the feature branch shows the held prompt arriving as its own request.
