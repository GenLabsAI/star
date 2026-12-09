# The 256 KiB cut is no longer silent (#52)

The threads API caps one event at 256 KiB. Star already shortened a longer
event to fit, but it did so silently: the account kept a shorter copy and
nothing on screen or in the record said so. Now the cut leaves a trace in
both places.

## What changed

- **The record.** When `fitPayload` shortens an event to fit the limit, the
  event payload gains a `shortened` object: what was cut (`message`, tool
  output, file content, …), the event size before and after, the client's
  payload limit, and one entry per part with its own before/after bytes.
- **The screen.** The recorder tells the TUI about the cut, and the chat
  shows one muted line under the turn:
  `… shortened to fit the 256 KiB event limit (255 KiB -> 128 KiB)`.
- Normal (under-cap) events are unchanged: no `shortened` field, no line.
- The 256 KiB limit itself, chunking and the thread/run shapes are
  untouched.

Two small corrections inside the cut path made the record survive: the
payload now trims the text field a part really has (the old code wrote both
`text` and `content`, doubling the shortened copy, so a single-part message
never fit), and it halves until the payload fits instead of once. Without
those, the record could not be stored at all.

## The frames

170x45 cells in a real pty (a 1700x1000 px window), full TUI in colour, one
caption each. The binary is built from this branch. The model is a scripted
local OpenAI-compatible endpoint (`stub_model.py`), because this machine has
no provider credentials; the agent loop, the message store, the thread
recorder, the 256 KiB cut and the TUI are the real code. The account is the
stand-in threads API in `serve.py`, named by `DECA_AGENT_API_BASE_URL`.

1. `frames/01-long-answer.png` — the scripted model answers with a 255 KiB
   build log and the TUI shows the end of it. The turn is still finishing;
   nothing is marked yet.
2. `frames/02-shortened-marker.png` — the same turn after the recorder
   stored it: `… shortened to fit the 256 KiB event limit (255 KiB -> 128
   KiB)` sits under the turn, while the full log is still on screen above
   it. The stored copy is the shorter one; the reader can see that.

## The recorded event

`frames/shortened-record.json` is cut from the stand-in API's copy of the
event Star actually sent:

```json
{
  "thread_id": "thread-1",
  "sequence": 2,
  "kind": "message",
  "role": "assistant",
  "stored_text_bytes": 128834,
  "shortened": {
    "what": "message",
    "event_bytes_before": 260814,
    "event_bytes_after": 130692,
    "limit_bytes": 204800,
    "cuts": [
      {"what": "message", "part": 0,
       "bytes_before": 257644, "bytes_after": 128834}
    ]
  }
}
```

The stored text ends with `… (cached: false)\n[truncated]`, so the tail that
was dropped is visible in the text as well as in the sizes.

## Re-running it

```sh
# python3 with pyte and Pillow, and a Go toolchain
python3 -m venv .prooftools/pyenv
.prooftools/pyenv/bin/pip install pyte pillow
bash artifacts/thread-cap-proof/record.sh
```

`record.sh` builds `bin/star` from the current tree, starts both stand-in
servers, records the pty, cuts the stills, and prints the stand-in API's
report. It uses a throwaway `HOME` and a fixture workspace under
`.proofwork/thread-cap`, so it never touches the real config or this
worktree's `.crush`.

`stub-requests.jsonl` is the audit trail: the title request, then one
`long-answer` request of 257,644 bytes. `frames/long-answer.cast` is the
colour recording every still was cut from.

## What is not proven

- No request reached `https://api.genlabs.dev`: the account routes are the
  stand-in in `serve.py`, matching the shapes in `internal/threads/api.go`.
- The model is a script. It does not prove that a real model writes 255 KiB
  on request, only that a real 255 KiB message is cut and marked.
- The server side of GenlabsAPI is a different repository and is not
  changed here. The record travels in the event payload, so the server
  keeps it; nothing re-renders it there.
