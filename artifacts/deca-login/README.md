# GenLabs sign-in for cloud runs

Star now signs in through the browser and saves the GenLabs session id:

```sh
star login           # opens the GenLabs sign-in page, saves the session
star logout deca     # forgets it
```

Cloud runs use that session as the `sessionid` cookie, so
`DECA_AGENT_API_BASE_URL` is the only variable a signed-in machine needs.

## Star side (merged here)

| Piece | Where |
| --- | --- |
| Loopback browser flow, `state` check, landing page | `internal/cloud/authflow.go` |
| Saved session (`~/.config/crush/deca-session.json`, mode 0600) | `internal/cloud/session.go` |
| `sessionid` cookie on user-side calls | `internal/cloud/client.go` |
| `star login` (defaults to GenLabs), `star logout deca` | `internal/cmd/login.go`, `internal/cmd/logout.go` |

The auth page defaults to `https://api.genlabs.dev/deca/v1/auth/cli` and
follows `DECA_AGENT_API_BASE_URL`; `DECA_AUTH_URL` overrides it outright
(used by the local proof below).

## Server side (needs a genlabsapi push)

`genlabsapi-cli-auth.patch` adds `GET /deca/v1/auth/cli`, which Star opens
with `?redirect_uri=http://127.0.0.1:<port>/callback&state=<nonce>`:

1. a valid `sessionid` cookie is handed straight back to the loopback;
2. otherwise the browser goes to `auth.genlabs.dev/login`, and the `code`
   it returns is exchanged for a fresh `Sessions` row;
3. only loopback `http` redirect URIs are accepted, so the page cannot be
   used as an open redirect that leaks a session id.

Apply it from a genlabsapi checkout:

```sh
git apply genlabsapi-cli-auth.patch
python -m pytest tests/test_cli_auth_routes.py -q   # 11 passed
```

Until that endpoint ships, the default auth page answers 404 and
`star login` cannot finish.

## Proof captured for this change

Run with the released `star-core` from `star-linux-amd64.tar.gz`
(v0.1.163, commit `e5dac43fe`); the auth server is the patched genlabsapi
blueprint served by Flask, with only its two database helpers stubbed.

```
star version v0.1.163
authorize_url=http://127.0.0.1:8899/deca/v1/auth/cli?redirect_uri=http%3A%2F%2F127.0.0.1%3A33749%2Fcallback&state=46d3f98b...
browser_flow_http=200
login_exit=0
You're now signed in to GenLabs. Cloud runs will use this session.
saved: ~/.config/crush/deca-session.json {"session_id": "browser-cookie-session", ...}
cloud status (no DECA_SESSION_ID set): GET /deca-agents/v1/jobs -> HTTP 200
api saw: {"cookie": "sessionid=browser-cookie-session", "authorization": ""}
logout deca --force -> Successfully logged out of GenLabs. (file gone)
```
