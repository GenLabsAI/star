# Cloud worker, live

All runs below are against the live API (`https://api.genlabs.dev`) and real
GitHub Actions runners, after both backend branches were merged to `main`.

## 1. Normal cloud turn still uses the sealed bridge

`normal-bridge-turn.txt` — a session created with no `harness`, driven over
the relay as the browser side:

```
initialize: ok
session: sess-cloud-1
2 + 2 = 4.
prompt result: {"result": {"stopReason": "end_turn", "usage": {...}}}
```

The job (`Deca ACP Session`, run 48893411115) completed with success.

## 2. A Claude turn goes to the Claude worker and fails loudly without a key

`claude-worker-live.txt` — a session created with `"harness": "claude-code"`
(dispatched `acp-session-claude.yml`), then `acp_init` with
`"harness": "claude-code"` and no credential:

```
Cloud Claude Code turn failed: The Claude Code harness needs a Claude
credential on this cloud machine. Set ANTHROPIC_API_KEY (or a Claude Code
login token) on the machine that starts the cloud turn.
```

## 3. The route refuses unknown harnesses

```
POST /deca/v1/cloud/acp/session  {"harness": "bogus"}
HTTP 400 {"error": "Unknown harness: bogus"}
```

## 4. One chat never reuses the other kind of runner

```
harness='claude-code' -> HTTP 200 workflow=acp-session-claude.yml reused=False
harness=''            -> HTTP 200 workflow=acp-session.yml        reused=False
harness='claude-code' -> HTTP 200 workflow=acp-session-claude.yml reused=False
```

The middle turn did not reuse the live Claude runner.

## Note on one failed bridge run

Run 48893991054 failed in "Run ACP bridge" with `Session not found`: I
deleted that session while the job was still starting it. That is my
cleanup, not the deploy.
