# Live output proof

Star shows tool output while the tool is still running.

`live-output-170x45.png` is one frame of the real `star` binary in a pty at
170x45 with `TERM=xterm-256color`, `COLORTERM=truecolor` and
`CLICOLOR_FORCE=1`. The recording carries 419 SGR colour sequences.

The frame is cut while the bash call is still running. Two output lines,
`tick 1` and `tick 2`, are on screen, and no later line is. The spinner still
says `Brrrrr...`, so the output arrived before the result.

The model behind the TUI is the scripted local endpoint in `stub_model.py`.
This machine has no provider credentials. The TUI, the agent loop, the bash
tool, its progress publisher and the renderer are the real binary built from
this worktree.

Re-record it:

```sh
go build -o bin/star .
python3 stub_model.py 8987 /tmp/requests.jsonl &
PROOF_FONTS=.devcache/fonts python3 capture.py "$PWD/bin/star" <workspace> \
  live-output-170x45.png /tmp/live-output.cast
```

`capture.py` needs `pyte` and Pillow, and a JetBrains Mono TTF pair.
