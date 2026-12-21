# Watchtower in Star Desktop: the plan

Issue #48. Design and plan only. No app code changed.

## What the screen shows

One screen shows every session you have running or just finished, on this
machine and in the cloud, in one list.

- **Every live and recent session, local and cloud, in one place.** Sessions
  are sorted by what needs you first: waiting on you, then running, then
  failed, then done and not yet read.
- **The helpers inside each session.** Each helper is a small chip under its
  session. It shows the helper name and its state.
- **State at a glance.** Colour and a word on each row: running (green),
  waiting on you (amber), failed (red), done and unread (blue). A small
  activity strip on the right shows work in flight.
- **Who, where, which model, how long.** Each row shows the project, where it
  runs (this machine, a machine name, or the cloud), the model, and the time:
  how long it has been running, or when it ended.
- **The question or the result.** A waiting session shows the question and its
  choices. A finished session shows a one-line result or error, so you do not
  have to open it.
- **Jump into a session.** Click "Open" or press Enter on a row. It opens in
  the normal chat screen. On the way back, "← Watchtower" returns to the list.
- **A quiet empty state.** When nothing is running or unread, the screen says
  so in plain words and offers "New session" and "Open history".
- **Stays readable with two or twenty.** The same list works for a few rows
  and for many. With many sessions, filters at the top narrow the list by
  state, and the rest scroll.
- **Live by itself.** The screen refreshes every 2 seconds. The top right says
  "Live · updated just now". There is no refresh key.

The look uses Star's own colours: the gold burst mark (#F5A623), the same
sidebar as Teams and History, clean rows, and thin borders. The mockups show
light mode and dark mode.

## How it gets the data

It uses the same data the terminal Watchtower screen already uses. The Go
core package `internal/watchtower` builds one snapshot. That snapshot has:

1. **The account list.** Star Cloud threads, runs, and events from the same
   threads API the terminal app uses. Each thread is a session. Each run gives
   the state, the model, the machine, and the start and end time.
2. **Live cloud state.** For active cloud threads, the hub state gives the
   pending question, queued prompts, and whether the run is live.
3. **This machine.** The local session store gives local sessions, their
   child sessions (helpers), and which session is busy. Local question batches
   mark a session as waiting on you.
4. **The links between the two.** The data folder keeps the map from a local
   session to its account thread, and the file `watchtower-seen.json` keeps
   which finished sessions you already opened.
5. **Helpers.** Helper state comes from `helper_run` events that the
   coordination layer already writes. Local-only sessions show their child
   sessions as helpers.

For Star Desktop, the plan is one new daemon call that returns this same
snapshot. The daemon already owns the account thread list for Desktop (patch
0022). So the desktop app and the terminal app read the same rows from one
place, with the same states and sort order. The screen asks for a fresh
snapshot every 2 seconds, or the daemon pushes one when the list changes. If
the account call fails, keep the last good list and show a short notice, as
the terminal does.

Opening a session uses what already exists:

- **A local session** opens in the desktop chat view, like any Star session.
- **A cloud session** opens the same cloud thread in the normal chat view,
  with its transcript, pending question form, and "stop run". An account with
  the view role gets a read-only chat and cannot send prompts or answers.

## What is missing today

- **Star Desktop has no Watchtower screen.** No sidebar entry, no route, no
  list. The terminal screen is the only place it exists.
- **No combined snapshot call from the daemon.** Desktop needs one daemon
  call that returns the Watchtower snapshot (account plus local sessions).
- **Desktop cannot open a cloud thread in chat yet.** The app has no cloud
  host transport. The account API needs a host endpoint, or Star needs a
  daemon in the cloud. Until then, a cloud row can open only a read-only
  transcript in Desktop, or tell the user to open it in the terminal.
- **Local-only sessions are thin.** When signed out, or with no account thread
  yet, the local store has no model, prompt, one-line result, waiting mark, or
  failed mark. Those fields stay empty. Nothing is made up.
- **Helper events are not guaranteed.** Helpers appear only where
  `helper_run` events were recorded. The account has no separate helper list
  route yet.

## Decisions for the owner

1. **List or canvas?** These mockups use one sorted list with helpers under
   each session. The terminal screen uses a canvas of cards placed by state.
   Pick one for Desktop. The list scales more calmly to twenty sessions; the
   canvas is more visual with two or three.
2. **Where does it live, and what does opening do?** Mockups put Watchtower
   as its own item in the left sidebar, and opening a session replaces the
   list with the normal chat view (back with "← Watchtower"). Other options:
   keep the list beside the chat in a split view, or make Watchtower the
   first screen the app opens to.
3. **What stays in the list, and can you answer in place?** Today a finished
   session stays as "unread" and leaves the list after you open it. The other
   option is to keep recent finished sessions until they age out. Also pick
   whether a waiting session can be answered right on the list (as the
   terminal card can) or only after it opens in chat (as these mockups show).
