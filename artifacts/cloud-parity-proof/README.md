# Cloud parity proof bundle (v0.1.178)

Everything below was produced by running the **released** `star-core` binary
(`star version v0.1.178`, sha256 `d466e4e1…e3d302`, tag commit `cfa2b5f8…`) in a
real TUI session against a recording local relay that plays the Agent Jobs API
and relay. The relay stored the exact JSON frames the client sent. Raw files are
in `captures/`; the relay source used is in `relay-source/`.

Release provenance: `captures/release-provenance.txt`.

## 1. Repo targeting, brief, and push (not sync back)

`captures/a-repo-image-retry-token-skip.jsonl` — the local repo's remote is
`git@github.com:acme/proofrepo.git`, and the client sent:

```
"repo_url":"https://github.com/acme/proofrepo","repo_branch":"main","repo_commit":"0380969"
```

`captures/a-prompt-with-image.json` — the prompt carried:

```
Cloud workspace brief from Star:
- The user is working in the GitHub repository https://github.com/acme/proofrepo on branch `main` at commit 0380969.
- If the repository is not present in your working directory, clone it with `git clone https://github.com/acme/proofrepo` ...
```

A prompt naming a different repo switched the target (second `acp_init` in
`captures/b-token-external.jsonl`) to
`"repo_url":"https://github.com/acme/otherrepo"` with empty branch/commit, and
`captures/b-prompt-external-repo.json` says to clone it because it is not the
start directory.

`/push` in the released TUI opened the command palette entry **Push Cloud Work**
and sent (`captures/a-messages.txt`, prompt stored in the session DB):

```
Commit all the changes you made on this cloud machine ... push them to branch
"star/cloud-a6aafaad" ... Report the branch name, commit SHA, and files changed.
```

`star/cloud-a6aafaad` is the first 8 chars of that session's ID
(`a6aafaad-fabc-4387-b67c-bc1215aa1ea5`), so the branch is per-session.

Nothing is copied back: the cloud worktree is never downloaded. The local test
repo's only untracked files after the turns were the files this proof created.

## 2. Hyper session forwarding

`captures/f-hyper.jsonl` — with the selected model configured as provider type
`hyper` (the shape a logged-in Hyper provider has), the released client sent:

```
"model":"hyper-sonnet","base_url":"https://hyper.invalid/v1","api_key_len":24
```

The TUI header showed `Hyper Sonnet via Charm Hyper`. This proves the client
forwards an existing Hyper endpoint and OAuth token downstream. It does not
prove a live Hyper login or token refresh during a very long run; that needs a
real Hyper session.

## 3. Attachments

`captures/a-repo-image-retry-token-skip.jsonl` — a 76-byte PNG attached through
the TUI file picker arrived as a native block whose bytes hash to the local file:

```
{"type":"image","mime":"image/png","bytes":76,"sha256":"8d9f70fbb7a826336945dd5220266ceae7c40f1ebe9824303835ca4a5fe0cb32"}
local: sha256 8d9f70fbb7a826336945dd5220266ceae7c40f1ebe9824303835ca4a5fe0cb32
```

The same session DB stores the exact base64 (`captures/a-messages.txt`).

Text, audio, arbitrary binary and the size/truncation paths are covered by
`captures/focused-tests.txt` (`TestPromptBlocksCarriesImagesAndText`,
`TestPromptBlocksCarriesAudio`, `TestPromptBlocksOversizeIsNamedNotSent`,
`TestPromptBlocksTextIsTruncated`, all PASS). Unlike the image, those were not
driven through the TUI end to end.

## 4. MCP parity

`captures/a-repo-image-retry-token-skip.jsonl` — `session/new` carried both
servers with `$PROOF_TOKEN` resolved locally and a literal value untouched:

```
proofmcp env: PROOF_TOKEN=secret123, LITERAL=kept
remote  headers: Authorization=Bearer secret123
```

## 5. GitHub token prompt

`captures/token-dialog.txt` — actual rendered dialog: masked field, "kept in
memory for this session only and is never written to disk", Enter/Esc paths.

Two released-binary runs:
- Skip: `"token_len":0,"token_prefix":""` (`a-repo-image-retry-token-skip.jsonl`).
- Paste: the field showed 17 dots; the frame carried
  `"token_len":17,"token_prefix":"ghp_PR..."` (`b-token-external.jsonl`).

A recursive grep for the pasted token string over the app HOME (config, logs,
state) and the repo's `.crush` returned nothing: `NO_TOKEN_ON_DISK`.

An environment token path also works: `"token_len":9,"token_prefix":"env-to..."`
(`d-generated-npm.jsonl`, `e-override.jsonl`).

## 6. Bootstrap

`captures/a-generated-setup.sh` is the generated script actually sent;
`sha256sum` of that file equals the frame's `setup_hash`
`663b7661…1b56ee`.

`captures/d-generated-npm-setup.sh` — a repo with `package.json` +
`package-lock.json` generated:

```
if command -v npm >/dev/null 2>&1; then npm ci; fi
```

`captures/e-override-setup.sh` — a repo with `.agents/setup` sent that file
byte-for-byte (`cmp` identical) and `setup_hash` = sha256 of the file
`14aa3cc9…623d5d`.

## 7. Per-orb permissions

Deferred as agreed; no claim.

## 8. Retries and reconnect

`captures/a-repo-image-retry-token-skip.jsonl` — the relay answered 503 five
times, then 200. Client attempt times:

```
23:44:23.972  attempt 1
23:44:24.973  attempt 2   (+1s)
23:44:26.974  attempt 3   (+2s)
23:44:30.975  attempt 4   (+4s)
23:44:38.976  attempt 5   (+8s)
23:44:54.977  attempt 6   (+16s)  -> session created, turn completed
```

`captures/g-reconnect.jsonl` — the relay dropped the WebSocket mid-turn after
frame 4, then:

```
connect 1 ... session/prompt ... DROPPING_CONNECTION_MID_TURN after_seq 4
connect 2 ... {"type":"acp_resume","since":4} ... RESUMED_AFTER_DROP
```

`captures/g-reconnect-messages.txt` — the stored assistant message is
`BEFORE-CRASHAFTER-CRASH`, with no duplication, and the turn ends normally.

## What is still not proven

- The sealed `opencode-action-harness` actually reading `repo_*`/`git_token` and
  cloning/pushing on GitHub (no write access to that repo; no real push was made).
- A real Hyper login/token refresh, and a real audio/text attachment through the
  TUI (unit-tested only).
- Windows/macOS TUI rendering of the token dialog (Linux pty only).
