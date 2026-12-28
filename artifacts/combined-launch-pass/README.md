# Combined desktop patch and Windows install pass (26 Dec 2026)

What was checked on the combined branch, and what still remains. No new
features, no `main` change, and no website copy edit. `main` stays
`e2229e77a`.

## Branch to merge

Merge **only** `fix/desktop-patch-proof`. It now contains
`fix/issue-84-windows-install-path` as well as the first-day pass at
`d3de83944`. Do not merge `fix/issue-84-windows-install-path` separately.

The merge combined:

- `0019-windows-install-identity.patch` from the Windows branch: publisher
  under `win.signtoolOptions`, `scripts/installer.nsh` cleanup of a stale
  `Paseo.lnk`, and the `include: scripts/installer.nsh` line.
- `0026-star-local-run-readonly.patch` and `0027-new-user-copy.patch` from the
  first-day pass.
- The Windows branch patch `0026-desktop-executable-names.patch` was renumbered
  to `0028-desktop-executable-names.patch` so all patch numbers are unique.
  Its content is unchanged. `patches/README.md` lists `0019` through `0028`.
- Windows install docs, `star-install.ps1`, and
  `launcher/tests/desktop_naming.rs` from the Windows branch. Both binaries are
  documented in `%USERPROFILE%\bin`.

## Checks, run twice

- Patch series: all 28 patches `0001` through `0028` apply with `git apply` to
  two clean Paseo `6d9c2f71` checkouts. Logs: `patch-apply-1.txt`,
  `patch-apply-2.txt`. The rebuilt build tree also applied all 28 cleanly:
  `paseo-worktree-apply.txt`.
- Launcher naming test: `desktop_naming.rs` 5/5 passed twice, including the new
  unique-number test and the `0019` installer-test. Logs:
  `launcher-desktop-naming.txt`, `launcher-desktop-naming-round2.txt`.
- Paseo desktop tests, each run twice: `api.test.ts` 5/5,
  `star-teams.test.ts` 10/10, `daemon-transport.test.ts` 10/10. Logs:
  `paseo-vitest-round1.txt`, `paseo-vitest-round2.txt`.
- Terminal checks, each run twice: `go build ./...` exit 0, `go vet ./...`
  exit 0, and one package at a time `go test ./internal/cloud`,
  `./internal/threads`, `./internal/ui/dialog`, `./internal/ui/model`,
  `./internal/cmd` all passed. Logs: `go-checks-round1.txt`,
  `go-checks-round2.txt`.
- Packaged Linux app: rebuilt from the combined patch tree. `BUILD_ALL_OK` in
  `paseo-build.log`; `Star Desktop` unpacked app launched on Xvfb with a fresh
  profile twice and showed the Teams tab both times. Run 1 (help account):
  `desktop-fresh-1/01-teams.png`; run 2 (fresh account, empty state):
  `desktop-fresh-2/01-teams.png`. Both exited 0 on window close.

## Day-one live walk

All screenshots are signed in against the live API unless marked.

| Surface | Screenshot | What it shows |
| --- | --- | --- |
| Website, fresh account | `site-fresh/site-fresh-signed-in.png` | Signed in at `genlabs.dev/star`; `What should Star build?`, new thread, repository field. |
| Website, Teams dialog, fresh account | `site-fresh/site-fresh-teams.png` | `You are not in a team yet. Create one below or accept an invite link.` |
| Terminal sign-in | `terminal-screens/13-terminal-auth-not-signed-in.png`, `14-terminal-auth-after-popup.png`, `terminal-login-success.txt` | Browser loopback finishes; page says `You’re all set / Star is now connected to GenLabs`; terminal says `You're now signed in to GenLabs...` and exits 0. |
| Desktop first screen | `desktop-fresh-1/00-start.png`, `desktop-fresh-2/00-start.png` | `No projects yet`, `Add project`, `Import session`, `Setup Star`. |
| Desktop empty state | `desktop-fresh-2/01-teams.png` | `No threads yet.` x3 and `No teams yet. Manage teams on genlabs.dev/star.` |
| No-credits thread, Desktop | `desktop-402/02-thread.png` | Plain line: `Your GenLabs account has no credits. Add credits at https://app.genlabs.dev/profile to run Star in the cloud.` |
| No-credits thread, website | `site-help/site-help-thread.png` | Still raw website copy: `[orb] setup FAILED`, `[cloud agent error: HTTPError: 402 ...]`, status `Failed`. |
| Unreachable API, Desktop | `desktop-network/01-teams.png` | `Could not reach the GenLabs API. Check your connection and try again.` |

Website and terminal walk outputs: `site-fresh/site-fresh-walk.txt`,
`site-help/site-help-walk.txt`, `terminal-login-success.txt`.

Text and state that still looks wrong:

- Website `genlabs.dev/star` still shows the raw setup failure and raw HTTP 402
  text on the 0-credit thread, and status `Failed`. The website source is
  owned by the website chat and is outside this repo.
- The website fresh account now creates a thread: `POST /deca/v1/threads`
  returned HTTP 201 this pass. The earlier fresh-account 403 did not reproduce.
- Blank verification email was not re-tested this pass; backend fix was in
  progress.
- Desktop empty state, first screen, terminal sign-in, no-credits line, and
  network line look right.

## Remaining gaps, in plain words

- **#84 Windows install:** the Windows installer itself was not built,
  signed, or installed on Windows here. This pass checks the patch series, the
  launcher naming tests, and the Linux packaged app only. A Windows build and
  sign-off are still needed.
- **Website copy (website chat, no Star issue number):** live
  `genlabs.dev/star` still shows raw 402/setup text, and the old wrong
  allowance/credits link wording. Fix belongs in the website repo and is owned
  by another chat.
- **Credited account (launch check, no issue number):** no successful cloud
  turn was tested. Both test accounts have 0 credits; a fresh cloud run failed
  setup cloning `github.com` on port 443. A credited account is still needed
  to prove a live cloud turn.
- **Backend account fixes:** fresh-account thread creation returned 201 this
  pass (fixed on the live API). Blank verification email was not re-tested.
- **Thread read 500:** seen briefly in the prior pass and not seen this pass;
  keep watching `GET /deca/v1/threads/<id>` before launch.
