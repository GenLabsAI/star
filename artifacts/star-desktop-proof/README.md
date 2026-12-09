# Star Desktop proof frames (issue #51)

Source branch `freebuff/4917cc7efbc432a5eb004784`, head `e981413b9`.
Proof branch `proof/star-desktop-51`.

Each frame is a full capture of the app at 1700x1000. No drawing, mock-up or
composed image is used.

## How the frames were made

1. Clone `getpaseo/paseo` at the pinned tag **v0.20.2**
   (`6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`). The log is in
   `patch-apply.txt`.
2. Apply `patches/0001` to `patches/0009` in order. All nine apply cleanly
   (64 files, +1037/-613).
3. `npm install`, then `npm run build:server` and `npm run build:daemon-web-ui`.
4. Make a Star store with `proof/make-star-store.mjs`: three projects, four
   sessions, real titles and times.
5. Start the daemon with a fresh `PASEO_HOME` and
   `CRUSH_GLOBAL_DATA` pointed at that store. The daemon imports the four past
   Star conversations at boot.
6. Open the daemon's web UI in a browser and capture the five screens below.

## The frames

| File | Stage | What it shows |
| --- | --- | --- |
| `frames/01-rebrand-welcome.png` | 1 | The app's welcome screen: the Star mark and "Welcome to Star Desktop". No Paseo name, no butterfly. |
| `frames/02-first-open-two-hosts.png` | 2 | First open with no setup wizard: the three Star projects are already listed, and the host picker has exactly two rows, this machine and Cloud. |
| `frames/03-hidden-claude-theme.png` | 3 | Settings > Appearance: seven themes, and Claude is not one of them. |
| `frames/04-past-star-conversations.png` | 4 | History: the four imported Star conversations, each with the "Past Star conversation" badge, its project folder and its last-used time. |
| `frames/05-account-area.png` | 5 | Settings > General: the Account area, "Not signed in", and the line that the GenLabs profile is not readable. |

## What the frames are not

- They are the web UI that the daemon serves, which is the same bundle the
  desktop shell loads. They are **not** a captured Electron window: this
  machine has no display server, and no Apple or Windows signing identity.
- The installer, the app icons, the window title and the executable name are
  not in any frame. Only a real packaged build shows them.
- Frame 5 was built with `account: true` in
  `packages/app/src/feature-flags.ts`. The shipped tree keeps it `false`, so
  the account area is absent from a normal build. That is what the flag is for.
