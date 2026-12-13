# Issue #72 proof: one mode, no yolo badge

Proof for GitHub issue #72. The feature branch is `feat/one-mode`, built on
`main` at `070a4ec4` (the #74 refused-call fix), and the frames were captured
at commit `047de7d9`.

The binary is the real `star` built from that tree with `go build -o /tmp/star .`.
A small local model server (`repro/fake_model.py`) answers as an
OpenAI-compatible provider and asks for one `bash` call. The terminal is a real
tmux pane at 120x35, and the frames are the text of that pane rendered to PNG.

| Frame | What it shows |
| --- | --- |
| `01-plain-tool` | Prompt, one command ran, final answer. No permission dialog, and the status bar has no mode badge. |
| `02-mode-menu` | `alt+m` lists Plan, Sysadmin, Yeehaw only. There is no YOLO row. |
| `03-hook-refused` | A `PermissionRequest` hook denies `bash`: the call fails (`1 failed`) and the run carries on to the final answer. |
| `04-hook-evidence` | The hook saw the bash call, returned `deny`, and the command never ran (`STAR-TOOL-RAN.txt` is absent). |
| `05-flag-yolo` | `--yolo` prints the plain sentence that the mode is gone, then runs. |
| `06-flag-normal` | `--normal` prints the matching sentence, then runs. |
| `07-flag-y` | `-y` prints the same sentence as `--yolo`, then runs. |

## Reproduce

```sh
# 1. Build the binary from feat/one-mode.
go build -o /tmp/star .

# 2. Start the fake model server (port 18080).
python3 repro/fake_model.py &

# 3. Work in a scratch git repo with repro/crush.json as its config,
#    and add repro/hook.sh as a PermissionRequest hook for the hook frames.

# 4. Plain frames.
tmux new-session -d -s plain -x 120 -y 35 "/tmp/star"
# accept or dismiss the init dialog, type the prompt, wait, then:
tmux capture-pane -p -t plain
tmux send-keys -t plain M-m     # the mode menu

# 5. Hook frame: add
#    "hooks": {"PermissionRequest": [{"matcher": "^bash$",
#      "command": "/tmp/proof/hook.sh"}]}
#    to the config and repeat. repro/evidence.sh prints the hook's input,
#    output, and the missing marker file.

# 6. Flag frames.
script -qec "/tmp/star --yolo run 'hello'" flag-yolo.txt
```
