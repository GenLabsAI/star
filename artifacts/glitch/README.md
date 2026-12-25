# Terminal drawing: real captured frames

These are real screens, not descriptions. `artifacts/glitch/pty_capture.py` runs a
binary in a real pseudo-terminal at a fixed size, sends keys, and dumps what a
terminal would show (rendered with `pyte`, a terminal emulator). The raw bytes of
each step are kept beside the text in the capture run.

`artifacts/glitch/fake_agent.py` is a small stand-in model server. It replays a
short session: a few shell/read calls, then a file write (the numbered code
panel), then a text answer. It exists so the same state can be produced in Star
and in the crush build Star was forked from.

## Reproduce

```sh
# one-time: a fake home with a local provider
mkdir -p /tmp/fakehome/.config/crush
cat > /tmp/fakehome/.config/crush/crushrc <<'EOF'
provider add deca \
  --type openai-compat \
  --base-url "http://127.0.0.1:8899/v1" \
  --api-key "sk-test" \
  --discover-models false
model add deca/deca-2.6-mini --name "Deca 2.6 Mini" --context-window 200000
model large deca/deca-2.6-mini
model small deca/deca-2.6-mini
EOF

python3 artifacts/glitch/fake_agent.py 8899 &
python3 artifacts/glitch/pty_capture.py \
  --bin ./bin/star-core --arg=--sysadmin \
  --cols 140 --rows 45 --home /tmp/fakehome --cwd /tmp/proj \
  --steps "wait:7,send:Please write the plan file,key:ENTER,wait:10,snap:chat,wait:2,snap:chat-late,key:TAB,key:PGUP,wait:0.6,snap:scrolled" \
  --out-dir /tmp/out
```

## What the frames show

| File | What it is |
| --- | --- |
| `star-before-logo-120x34.txt` | Star before the fix. The first row of the wordmark reads `de el`. |
| `star-after-logo-120x34.txt` | Same screen after the fix. The row reads ` devel`. |
| `star-panel-140x45.txt` | Star, current code: a `Write` tool call drawn as a numbered code panel over a transcript that scrolled. Nothing shows through the panel; the transcript ends where the panel starts. |
| `star-panel-after-fix-140x45.txt` | Same screen with this branch's changes. Only the wordmark row and the clock differ. |
| `star-scrolled-140x45.txt` | The same session after focusing the chat and scrolling up. No copied rows, no drift. |
| `star-resized-80x24.txt` | The same session after a live resize from 120x34 to 80x24. The narrow layout is complete on the first frame. |
| `crush-fork-panel-140x45.txt` | The crush commit Star was forked from (`229c5d2bd`), same session, same size. This is what the reported glitches look like: `E`, `✓ Wr` and `✓ Wr` stranded at the left edge of the code panel, `---e this to any AI coding agent` (an old row's tail) and inline code that lost its words. |

Read the two panel frames side by side:

```
star-panel-140x45.txt
       1   # The "lift" experiment prompt
       3   Give this to any AI coding agent with shell + Python. It builds a
       9   ---

crush-fork-panel-140x45.txt
    E  1   # The "lift" experiment prompt
   ✓ Wr3   Give this to any AI coding agent with shell + Python. It builds a
       9   ---e this to any AI coding agent with shell + Python. It builds a
```

The left column of the crush frame holds pieces of rows that are no longer part
of the frame. The Star frame has none.
