# Watchtower speed pass + launcher splash wordmark

Date: 2026-12-28

Branch: `fix/watchtower-speed`, created from `fix/star-web-fixes` at
`c5d467def0d69aaed0936887b078584eba252b21`. Only this branch is pushed.

Live measurements used the existing `DECA_API_KEY` in this workspace against
`https://api.genlabs.dev` (112 threads, 121 runs). No key or token is printed
or written to any file. Stub measurements used
`scripts/stub_api.py` on localhost with 50 ms per-request delay and are marked
**stubbed** below.

## 1. What one refresh calls

Read in `internal/watchtower/watchtower.go`, `internal/threads/api.go` and
`internal/cloud/hub.go`:

| Call | Path | When | Notes |
| --- | --- | --- | --- |
| `ListThreads` | `GET /deca/v1/threads` | every refresh, serial | 112 threads, ~50 KB, ~1.2-1.3 s live |
| `ListRuns` | `GET /deca/v1/runs` | every refresh, serial after threads | 121 runs, ~42 KB, ~1.35 s live |
| `GetThread(..., 60)` | `GET /deca/v1/threads/{id}?events=60` | background, up to 4 per tick, 4 worker slots | one per thread; not awaited by `Refresh`; ~1.3 s, 2.8 KB live |
| `HubThreadState` | `GET /deca/v1/threads/{id}/state` | awaited, up to 8 per tick, 8 concurrent | one per active or failed-with-no-reason row, ~1.3 KB, 1.8-3.4 s live |
| `UnreadThreads` | `GET /deca/v1/threads/unread` | every refresh, serial after hub | live route returned HTTP 500 `retryable:false`, retried 5 times = 19.0 s |

`refreshHub` is the only network work awaited after the two list calls. The
transcript calls run in background goroutines and are not part of the refresh
wall time.

## 2. Live per-call breakdown (live, before)

`before/live-per-call.json`:

- `ListThreads`: HTTP 200, 1.201 s, 50,322 bytes
- `ListRuns`: HTTP 200, 1.353 s, 41,976 bytes
- 14 failed threads, `/state` with 8 concurrent: wall 5.13 s; per call
  1.82-3.36 s, ~1.3 KB each
- one `GetThread?events=60`: HTTP 200, 1.305 s, 2,822 bytes
- `UnreadThreads`: HTTP 500 five times, 0.79-0.82 s each plus 1+2+4+8 s
  backoff = 19.0 s wall

First refresh wall 23.3 s = serial lists (~2.5 s) + cold hub states (~2 s) +
unread retry loop capped by its 20 s context.

## 3. Causes fixed

1. **`threads.Client` retried a non-retryable 500.** The unread route returns
   `{"code":"internal_error","retryable":false}`; `do` retried every 5xx
   regardless. It now returns immediately when the body explicitly says
   `"retryable": false`. Retryable 503s still retry with the same backoff.
   This removed ~19 s from every live refresh.
2. **Thread list, run list and unread count ran one after another.** They do
   not depend on each other, so `Refresh` now starts all three together and
   waits for each result. Error handling and displayed fallbacks are the same.
3. **Finished failed threads and runless "starting" threads asked the hub on
   every tick.** The live account has 14 failed threads (some with an empty
   `failure_reason`) and 8 threads with no run whose thread state is `active`.
   Their `/state` reply does not change; the next run arrives in `ListRuns`.
   The hub answer for a terminal failed row, or a starting row with no live
   run, is now kept for the existing idle window (60 s) instead of 1.5 s.
   Active rows with a live run still refresh every 1.5 s.

Behaviour check: one-shot snapshots before and after, canonicalised and
matched by session id, are identical for all 112 sessions
(`after/live-before-after-compare.json`, `identical_canonical: true`).
Permission arrays and equal-`LastActivity` tie order are ignored because the
API returns the same permission set in a different order per response and the
existing map iteration already randomises ties.

## 4. Before and after timings

### Live (`https://api.genlabs.dev`, 112 sessions)

| Measure | Before | After |
| --- | --- | --- |
| First refresh (process start to first `watchtower --json` line) | 23.32 s | 3.49 s |
| Steady refresh (refresh compute; watch loop adds 2 s sleep) | ~23 s | ~1.2-1.7 s |
| Second/third refresh while hub cache warms remaining failed rows | ~23 s | ~3.1-3.3 s |
| One-shot `star watchtower --json` | 23.18-23.98 s | 3.54-3.69 s |
| TUI `/watchtower` open-to-loaded (real dashboard) | 24.24 s | 4.56 s |
| Signed-out one-shot `star watchtower --json` | 0.426 s | 0.182 s |

Files: `before/live-watch-timings.json`, `after/live-watch-timings.json`,
`before/dashboard.png`, `after/dashboard.png`.

Signed-out makes no network calls; the difference is process startup noise.

### Stubbed (local stub, 50 ms per call)

| Sessions | Before first / steady refresh | After first / steady refresh |
| --- | --- | --- |
| 0 | 0.58 s / 0.15 s | 0.48 s / 0.05 s |
| 1 | 0.50 s / 0.20 s | 0.53 s / 0.05 s |
| 400 | 1.55 s / 1.26 s | 1.27 s / 0.11 s (second tick 1.14 s while hub cache warms) |

All cases returned the same session count and unread count before and after.
File: `after/stub-cases.json`.

## 5. Left alone, and why

- **First refresh is still ~3.5 s live.** It must read 8 cold `/state`
  replies for failed/starting rows to keep the failure reasons on the first
  screen; each reply takes ~2-3 s on the live API. Raising the 8-call cap
  would change request load, not the latency floor.
- **Background `GetThread?events=60`** still fetches 4 threads per tick on 4
  workers. It is not on the refresh path and its events build the prompt,
  recent events and helper list. Asking for 30 events instead of 60 would
  change the prompt shown for long threads, so it was not changed.
- **Thread and run list payload sizes** (~50 KB / ~42 KB) come from the API
  objects; there is no summary route in use.
- **`maxEventsFetches`, event cache ages and hub rotation** set how fast
  cards fill in; changing them would change visible behaviour.
- **Equal-`LastActivity` tie order** comes from pre-existing map iteration in
  `Refresh`; not touched.

## 6. Launcher splash wordmark

`launcher/src/splash.rs` now uses the same 23-cell, three-row block mark as
`internal/ui/logo.renderStarWordmark`:

```
▄▀▀▀▀ ▀▀▀▀▀ ▄▀▀▀▄ █▀▀▀▄
▀▀▀▀█   █   █▀▀▀█ █▀▀▀▄
▀▀▀▀▀   ▀   ▀   ▀ ▀   ▀
```

The light sweep now travels across `w - 1` cells so its midpoint lands on the
odd-width mark's centre cell; the existing centre-bloom test passes again.
`wordmark_matches_the_app_logo` asserts the new rows and width 23.
`launcher/splash_contract.json` was re-pinned deliberately with
`go run ./tools/splashguard -update -reason "launcher splash uses the same
23-cell block STAR wordmark as the TUI; sweep midpoint aligns to the
odd-width centre cell"`, and `launcher/SPLASH_REGRESSIONS.md` has section 10.

Screenshot: `after/splash-settled.png` (settled frame from the real
`splash_filmstrip` example). The splash now matches the TUI mark.

## 7. Checks run

| Check | Result |
| --- | --- |
| `go build ./...` | pass |
| `go vet ./...` | pass |
| `GOOS=windows go build ./...` | pass |
| `go test ./internal/threads -count=1` | pass |
| `go test ./internal/watchtower -count=1` | pass |
| `go test ./internal/cmd -run TestSplash -count=1` | pass |
| `go run ./tools/splashguard` | splash contract: ok |
| `cargo test --release` in `launcher/` | 66 + 2 + 5 passed, 0 failed |
| `gofmt -l internal/threads internal/watchtower` | clean |

The launcher binary itself was not run in a terminal; the splash proof is
from the real `splash_filmstrip` renderer example.
