# Proof · issue #61 · Credits

Terminal frames recorded from the real Star binary against the live Deca
API. The frames are plain text captures of the terminal screen, produced by
`proof/issue-61-credits/capture.py` (a pty recorder; it renders the escape
sequences with `pyte` so the frames are exactly what the terminal showed).

No API key, session id or email appears in a frame: the recording only keeps
the screen, and Star never prints credentials.

## What the backend offered

`POST https://api.genlabs.dev/get_user_credits` is the only route that
returns a credit balance. With a Bearer API key or a web session id it
answers `{"credits": 4750}` from the account's `"Users".credits` column —
the same column the gateway deducts from. Nothing else returns a balance:
`/deca/v1/ui/usage` is the web chat's weekly spend against a fixed $5,
`/deca/v1/profile` has no balance, and no route returns the cost of one run.

So a run's cost is measured, not estimated: the ledger is read at the start
of the run, after each finished step and at the end, and the difference is
what the run cost. The gateway charges in a background thread about a second
after the reply, so Star asks once more three seconds after the run ends.

## The frames

| Frame | What it shows |
| --- | --- |
| `01-live-balance.txt` | Live read: `4,750 left` in the sidebar after a run finished against the live API. No run cost line: this account is not debited by the gateway, and Star does not turn an unmoved ledger into "0". |
| `02-live-low-balance.txt` | Live read for an account with nothing left: `0 left` and the one warning line. |
| `03-signed-out-run-continues.txt` | No credential: `unknown · not signed in`, and the run still answers. |
| `04-server-down-run-continues.txt` | API unreachable: `unknown · server did not answer`, and the run still answers. |

## Reproduce

```sh
go build -o bin/star ./main.go
export DECA_API_KEY=...                 # a signed-in account
export STAR_PROOF_SESSION_ID=...        # optional: a session with 0 credits
python3 proof/issue-61-credits/capture.py bin/star "$PWD/.proofwork/issue61"
```

The recorder needs `pyte` (`pip install pyte`). The other two stages swap the
model provider for a local stub, so the "run still answers" half needs no
network.
