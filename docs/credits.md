# Credits

Credits is the account readout: how many Deca credits the signed-in Star
account has left, what the run in progress has cost so far, and what the
last run cost. It is the same money the Deca website shows, in the place
the work happens.

$1 is 1000 credits. The number is the account's own ledger, never an
estimate.

## Where it shows

| Surface | What it shows |
| --- | --- |
| TUI header | `4,750 credits`, or `credits unknown` |
| TUI sidebar | `Credits` with `4,750 left`, `this run 12.5`, `last run 18` |
| TUI, one line | a low balance notice, once per crossing |
| TUI, one line | why the balance is unknown, when it cannot be read |
| `star credits` | `4,750 credits left` |
| `star credits --json` | `{"credits":4750,"known":true}`, or `{"known":false,"reason":"not signed in"}` |
| Star Desktop sidebar | the same number and the same unknown line |

## The backend

One route returns the balance for a signed-in account:

```
POST https://api.genlabs.dev/get_user_credits
Authorization: Bearer $DECA_API_KEY      # or {"session_id": "..."} in the body
-> {"credits": 4750}
```

It reads the `"Users".credits` column, which is the same column the model
gateway deducts from (`BillingManager.bill_generation`), so the figure is
the ledger and not a calculation of ours. `internal/credits` is the client.

Every other money route is a different number:

- `GET /deca/v1/ui/usage` returns the web chat's last seven days of spend
  in dollars and a fixed `limit` of 5.0. That is the web chat's weekly
  allowance, not the credit balance.
- `GET /deca/v1/profile` returns the name, email and system prompt. It has
  no balance.
- `GET /deca/v1/usage` returns spend totals by model and by day for the web
  session. It has no balance and no per-run figure.

There is no route that returns what one run or one thread cost. Credits
therefore measures a run from the ledger: it reads the balance when the run
starts, reads it again after each finished step (the moment the gateway
charges), and reads it once more when the run ends. The difference is the
run's cost. The gateway charges in a background thread, so if the closing
read still shows the starting balance, Star asks once more three seconds
later and only states a cost it saw.

## The rules the readout follows

- **No invented numbers.** A balance that cannot be read is `unknown` with
  one short reason: `not signed in`, `server did not answer`,
  `server sent no balance`. A previous figure is dropped rather than shown
  stale.
- **No claiming a run was free.** A run the ledger has not charged yet
  shows no cost; zero would say it was free.
- **A top-up mid-run is not a cost.** If the balance rises while a run is
  in progress, that run's cost is unknown rather than negative.
- **The low balance notice is said once.** Below 1000 credits ($1) Star
  says one line, and says it again only after the balance goes back above
  that line and crosses it again.
- **No polling.** The balance is read at the start of a run, after each
  finished step, at the end of a run, when a session opens, and when the
  window regains focus in Star Desktop. There is no idle timer.
- **Nothing blocks a run.** Every read is a background request with a
  10-second timeout. A failed read changes only the readout.

## Desktop

`patches/0019-desktop-credits.patch` adds a line to the Star Desktop
sidebar. Electron main runs `star credits --json` and passes the parsed
value to the app, the same way the Cloud host bridge runs
`star cloud session --json`. The app shows the number, or the unknown line
with its reason; it never rounds a value it was not given.
