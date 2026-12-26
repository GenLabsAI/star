# First-day new person pass (26 Dec 2026)

What a brand new person sees on each way into Star, and what this pass fixed.
No new features and no billing change. Work stays on `fix/desktop-patch-proof`;
`main` is unchanged.

## What a new person sees

| Surface | First screen | Empty state | Zero-credit cloud turn |
| --- | --- | --- | --- |
| Website `genlabs.dev/star` | `Sign in with GenLabs` popup; sign-up returns to the site signed in as the new account. After sign-in the page shows `What should Star build?`, `New cloud thread`, starter prompts and `No threads yet. Start your first one from the prompt on the right.` See `screens/06-site-empty-signed-in.png`. | Teams dialog: `You are not in a team yet. Create one below or accept an invite link.` See `screens/07-site-teams-empty.png`. | A fresh account cannot create a cloud thread yet: `POST /deca/v1/threads` returns 403 and the site says `You do not have permission to send prompts in this team thread.` That sentence is wrong for this case (blocked on the website source). On an existing 0-credit thread the site shows raw text: `[orb] setup FAILED: ...` and `[cloud agent error: HTTPError: 402 Client Error: Payment Required for url: ...chat/completions]`, status `Failed`, and no credits link. See `screens/17-site-402-before.png`. |
| Terminal `star login` | Prints the browser URL and waits. Browser shows `Hand this session to Star`; signing in finishes the loopback and the page says `You’re all set / Star is now connected to GenLabs / Closing in 5 seconds…`. Terminal prints `You're now signed in to GenLabs...` and exits 0. See `terminal-login-success.txt`. | `star teams list` prints `No teams yet. Manage teams on genlabs.dev/star.`; Team Threads dialog prints `No team threads yet.`; an empty cloud thread prints `No messages in this thread yet.` | Opening the 0-credit thread at `/teams` shows one plain line: `Your GenLabs account has no credits. Add credits at https://app.genlabs.dev/profile to run Star in the cloud.` No raw HTTP text and no `cloud-runner` line. See `logs-tui-402-after.txt`. |
| Star Desktop (fresh session) | Opens on `star://app/open-project`, not a blank window. Shows `No projects yet / Add a project to get started`, with `Add project`, `Import session` (`Open a Star session you started in a terminal`), `Setup Star` and the sidebar. See `desktop-fresh/00-start.png`, `desktop-fresh/capture.txt`. | Teams shows `Your threads / No threads yet.`, `Shared with you / No threads yet.`, `Team threads / No threads yet.`, `Your teams / No teams yet. Manage teams on genlabs.dev/star.`, and `Open a team thread`. See `desktop-fresh/01-teams.png`. | The 0-credit thread shows `Assistant` followed by the same plain credits line and link as the terminal. Status words are `Failed` and `Stopped`. See `desktop-402/02-thread.png`, `desktop-402/capture.txt`. |

Wrong or expired terminal sign-in link: the callback page says `Sign-in failed / GenLabs sign-in returned the wrong state: this link is no longer valid. Run \`star login\` again.` and the terminal error box says the same sentence, once, with `ERROR`. See `screens/18-terminal-wrong-state-after.png` and `terminal-wrong-state.txt`.

Network error (tested live on Desktop with an unreachable API): Teams shows `Could not reach the GenLabs API. Check your connection and try again.` See `desktop-network/capture.txt`. Terminal and Paseo code use the same sentence.

## What changed in this pass

- `internal/cloud/usertext.go`: one set of plain sentences shared by the terminal. It turns raw 402 / payment-required / allowance text into the no-credits line, maps network failures to the network line, and turns setup failures into plain repo/setup advice. `internal/cloud/hub.go`, `hub_turn.go`, `runner.go`, `thread.go`, `internal/threads/work.go` and the terminal UI use it.
- Terminal errors and empty states: `internal/cloud/authflow.go` (plain wrong/expired link message, no double period, plain callback page), `internal/ui/model/cloudthread.go` (run failed/stopped and action events no longer show `cloud-runner`; action text is plain), `internal/ui/model/ui.go`, `internal/cmd/teams.go`, `internal/cmd/session_cloud.go`, `internal/ui/dialog/{teams,cloud_thread}.go`.
- Paseo patch `patches/0027-new-user-copy.patch` (on top of `0001`–`0026` at Paseo `6d9c2f71`): adds `cloud-text.ts`; maps 402 and network errors in the API client; normalises raw cloud error text in timeline rows, live ACP chunks and team-thread messages; matches empty/team/thread wording and `Failed`/`Stopped`; adds `fetch failed` to network mapping. `patches/README.md` lists `0027`.
- No billing, backend or `main` change.

## Checks

- Go: `go build ./...` and `go vet ./...` exit 0. Tests ran one package at a time and passed: `internal/cloud`, `internal/threads`, `internal/ui/dialog`, `internal/ui/model`, `internal/cmd`.
- Paseo: `api.test.ts` 5/5, `star-teams.test.ts` 10/10, `daemon-transport.test.ts` 10/10. Logs: `paseo-vitest-*.txt`.
- Patch `0027` applies cleanly after `0001`–`0026` (checked in a clean worktree).
- Star Desktop unpacked Linux build launched on Xvfb with a fresh `PASEO_HOME`; app exited 0 on window close in all three runs. The installer targets (AppImage/tar.gz) were not waited for in the final text rebuild; the unpacked app is the one tested.

## Still blocked

- Website source is not in the Star repo, so these live `genlabs.dev/star` texts still need a fix in the website repo and from ccocks: the 403 wrong-team message for a new account that cannot create a thread, the raw 402 and setup-failure thread text, the `Your weekly allowance is used up.` fallback with the wrong `https://genlabs.dev/account` credits link, and its empty/network wording.
- Fresh account: `POST /deca/v1/threads` returns 403 Forbidden, so a true new account cannot start a cloud turn at all. The verification email arrives blank (`mail_size: 0`, body `<pre></pre>`), though sign-in works.
- No credited account was available, so a successful cloud turn was not tested. The help account has 0 credits and its new cloud run failed setup (`[orb] setup FAILED: ... Failed to connect to github.com port 443`), so zero-credit was read from an existing 402 thread.
- The thread read endpoint returned HTTP 500 briefly during this pass (`Could not read the thread` / `Could not read the thread state`) and recovered to 200; it should be watched before launch.
- Website hosted JS `/js/star.js` still uses the old wording until the website fix lands.
