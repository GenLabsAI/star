# Issue #63: copy out of the Star TUI

Reproduction harness and frames for
[issue #63](https://github.com/GenLabsAI/star/issues/63). Star is the real
binary built from this worktree. The model behind it is a scripted local
endpoint (`stub_model.py`) because the proof machine has no provider
credentials, so a reply with a command, a diff and a wrapped paragraph is
always there to select.

Every byte Star writes to the terminal is captured. The clipboard text in the
frames is decoded from the OSC 52 sequence in that capture. OSC 52 is how a
terminal asks the terminal emulator to set the clipboard, and it is the only
channel a remote or cloud session has: the machine Star runs on has no access
to the user's local clipboard. The frames therefore show exactly what a
remote terminal would put on the user's clipboard.

## Files

- `record.py` — drives the real binary in a pty at 120x36 and records the
  output; `key-copy`, `mouse-copy`, `repeat-copy` and `resize-copy` scenarios.
- `matrix.py` — one copy gesture per fresh session, with the range it dragged
  over, so a gesture that copies nothing can be named.
- `stub_model.py` — the scripted OpenAI-compatible model.
- `shot.py` — renders a capture plus its decoded clipboard text into a PNG.
- `frames/` — before and after frames for the three gestures below.

## Reproduce

```sh
go build -o bin/star-core ./main.go

# A workspace that points Star at the scripted model.
mkdir -p run/home run/workspace
cat > run/workspace/crush.json <<'JSON'
{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": "http://127.0.0.1:8981/v1", "api_key": "test",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 200000}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}
JSON

python3 artifacts/issue-63-copy/stub_model.py 8981 run/stub.jsonl &
python3 artifacts/issue-63-copy/matrix.py drag-up-from-empty run
python3 artifacts/issue-63-copy/shot.py run/matrix/drag-up-from-empty.bin out.png "title"
```

`STAR_BIN` points the harness at another binary, which is how the "before"
frames were made from `origin/main` without the fix.

## What the frames show

| Gesture | Before | After |
| --- | --- | --- |
| Press in the empty chat area below the answer, drag up over it, release | nothing is copied, no message | the answer is copied |
| Drag from the answer down into the empty chat area | the copy stops at the pointer column (213 of 342 characters) | the whole answer is copied |
| Select one line with the mouse, then press `c` | the whole message is copied, the selection is ignored | the selected line is copied |

## Not reproduced

The owner's Windows terminal, and the clipboard behaviour of the native
backend on Windows, could not be run on this machine. The native clipboard is
unavailable here, so every capture exercises the OSC 52 channel only.
