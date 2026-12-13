# Issue #66 — search your own sessions (proof)

Frames from a real terminal on a seeded account: 5 sessions, 4,008 messages
(4,000 of them in one old session). The database is a normal `crush.db` built
by the same schema and migration the app uses.

Branch with the code: `feat/session-search`.

## What each frame shows

| Frame | What it shows |
| ----- | ------------- |
| `01-cli-deploy.typescript` | Raw pty capture (`script`) of `star session search deploy`. Four hits in **two sessions**: "Ship the deploy pipeline" (title hit plus two messages) and "Release notes for v2" (one message). Each hit prints its time, the session hash and title, and a one-line excerpt. The last line names the command that opens the best hit. |
| `01-cli-deploy.txt` | The same capture with colour codes removed, for reading. |
| `02-cli-no-hits.txt` | `star session search kubernetes`: "No hits" for the local side, and the cloud line still says the cloud side was not searched. An empty cloud side is never shown as "no match". |
| `03-cli-json.json` | `--json`, the shape Star Desktop's bridge can call: `hits[]` with session, kind, time, excerpt, plus `cloud.status` and `cloud.route`. |
| `10-tui-search.txt` | The TUI search dialog (ctrl+p → search, then `deploy`). Hits from two sessions, each row showing the session title and the time. The cloud line sits under the query. |
| `11-tui-opened.txt` | After pressing Enter on a hit: the session opens at its transcript ("The release job waits on a health check…"). |
| `12-clientserver-search.txt` | The same search in client/server mode: this terminal is a client, the sessions live in a `star server` process started by hand. The hits are the server's answer to `GET /v1/workspaces/{id}/search`, and each row still shows the session title and the time. |
| `13-clientserver-opened.txt` | Enter on the first hit in client/server mode: the session opens at its transcript. |
| `04-timing.txt` | Query time on this account: 0–1 ms across 10 runs, whole command 0.05–0.06 s including process start. |

## How it stays fast

- Message text is searched in the existing SQLite **FTS5** table
  (`messages_fts`, `porter unicode61`). One indexed `MATCH` query with `bm25`
  ranking and a `LIMIT`; it never reads transcripts in Go.
- The index is written when a message is saved, so a search pays nothing for
  indexing.
- Titles are matched on the `sessions` table, which is tiny next to messages,
  and capped at a quarter of the result limit so a common word in titles cannot
  crowd out message hits.
- The TUI waits 150 ms after the last key before searching, and drops results
  from an older query.

## What is not in this proof

- **Cloud sessions.** The account API has no call that lists or searches an
  account's cloud sessions. The command says so in one line and the JSON
  carries `cloud.status: "unavailable"` with the route that is missing:
  `GET /deca/v1/cloud/sessions?q=<text>`. Cloud turns run from this machine
  already write into the local database, so those sessions are found here.
- **The Star Desktop patch, not run.** `patches/0019-session-search.patch` adds
  the desktop patch this proof was missing: the History search calls
  `star session search <words> --all --json` through the desktop bridge, the
  same way `patches/0006-cloud-host.patch` calls `star cloud session --json`.
  Each hit shows the time, the session title and one line around the match, and
  opening it goes to the imported thread or shows `star session show --json`
  read-only. The patch applies on top of patches 0001-0018 and the app
  typechecks with it, but I did not run the built desktop app, so no frame here
  comes from it.

## Reproduce

```sh
# 1. Branch
git switch feat/session-search

# 2. Seed a database (test helper, not committed) or use your own account
go test ./internal/search -run TestSeedProofDB   # with PROOF_DATA set

# 3. Terminal
star --data-dir <dir> session search deploy
star --data-dir <dir> session search deploy --json

# 4. TUI
star --data-dir <dir>        # then ctrl+p, "search", Enter, type "deploy"

# 5. Client/server mode: the search runs in the server
star --data-dir <dir> server --host unix:///tmp/proof.sock
CRUSH_CLIENT_SERVER=1 star --data-dir <dir> --host unix:///tmp/proof.sock
```
