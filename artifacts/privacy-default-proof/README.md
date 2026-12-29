# Privacy default proof: new TUI threads are private

Date: 2026-12-29. Accounts: `teamgrid1228-owner@maildrop.cc` and
`teamgrid1228-member@maildrop.cc`. Team: `TeamGrid 1228`. Project:
`github.com/genlabsai/teamgrid-1228`.

## Cause

The TUI client did not send a `visibility` value on
`POST /deca/v1/threads`. The server default for a missing value is public,
so the new thread was team-public.

## Fix

- `internal/threads/api.go`: `CreateThread` now sends
  `"visibility": "private"`.
- `internal/cloud/terminal.go`: `CreateThread` now sends
  `"visibility": "private"`.
- `patches/0025-star-web-genlabs-host.patch`:
  `createGenLabsCloudThread` now sends `visibility: "private"` for Star
  Desktop and Star Web.

No server code changed.

## Proof

Built binary: `/tmp/star-privacy-proof/star` from this worktree.

Run the proof with `STAR_PROOF_PASSWORD` set to the test account password:

```sh
STAR_PROOF_PASSWORD='...' /tmp/privacy-venv/bin/python artifacts/privacy-default-proof/run_proof.py /tmp/star-privacy-proof/star
```

`run_proof.py` starts the real TUI in a 140x45 pty, signed in as the owner
with the saved session from `POST /login`, in a git clone with origin
`https://github.com/genlabsai/teamgrid-1228.git`. A local recording proxy
forwards account calls to `https://api.genlabs.dev` and logs the thread
create request and response. A local stub model answers the one local
turn. The real TUI, recorder, account API, team, privacy value, and member
refusal are all live.

Result (`proof.txt`, `server-exchange.jsonl`):

- `POST /deca/v1/threads` count: 1
- Request: `{"project_key":"github.com/genlabsai/teamgrid-1228","source":"local","title":"","visibility":"private"}`
- Response: HTTP 201, `"visibility":"private"`, thread
  `78cb5a8e-ab4d-4852-896f-f07fac77f9a1`
- Owner `GET /deca/v1/threads/<id>`: HTTP 200, `visibility=private`
- Member `GET /deca/v1/threads/<id>`: HTTP 404 `{"error":"not found"}`
- Member thread list: HTTP 200, 13 threads, new thread absent
- RESULT: PASS

The one thread was not deleted. The initial new-thread screen is in
`new-thread-screen.txt`; the turn result is in `after-turn-screen.txt`.
