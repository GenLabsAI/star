## A refused tool call no longer ends the run

**What was wrong.** When you refused a tool call, Star told the agent to stop
the turn. The model never saw the refusal, and `star run` printed nothing.
In yolo mode there was a second gap: the mode answered the request before the
permission hook ran, so a yolo run never ran the hook at all.

**What changed.**

- A refused call now gives the agent the message `User denied permission`, and
  the run carries on. The agent reads it and picks another way.
- `PermissionRequest` hooks now run in every mode, yolo included. A hook can
  still allow or refuse a call.
- Star now starts in yolo when no mode is set. `--normal` still brings the
  prompts back, and `plan` is unchanged.
- The docs and `schema.json` match the new default.

## Proof from a real terminal

I ran the real built `star-core` in a 170x45 truecolor terminal. The model was
a scripted local stand-in on `127.0.0.1`, with no network and no key. A real
`PermissionRequest` hook refuses `touch forbidden.txt` and stays silent for the
next command.

**1. Before, prompts on.** The hook refused once, the run printed no answer,
the exit code was 0, and the model log stops at the refusal. The agent never
spoke again.

![before, prompts on](https://raw.githubusercontent.com/GenLabsAI/star/77fc79656/proof/issue-47-refusal/frames/before-1-refusal-ended-run.png)

**2. Before, yolo.** `forbidden.txt` was created and the hook log is empty.
Yolo never even asked the hook.

![before, yolo](https://raw.githubusercontent.com/GenLabsAI/star/77fc79656/proof/issue-47-refusal/frames/before-2-yolo-skipped-hook.png)

**3. After, yolo.** The hook fires twice (`call_1` touch, `call_2` echo). The
model is given `User denied permission`, then goes on, writes `continued.txt`
instead, answers, and the run exits 0. `forbidden.txt` is not there.

![after, yolo](https://raw.githubusercontent.com/GenLabsAI/star/77fc79656/proof/issue-47-refusal/frames/after-1-run-continued.png)

## Test result

- `go build ./...` ok
- `go test ./internal/permission` ok
- `go test ./internal/config -run TestOptionsDefaultMode` ok
- the bash denial tests ok

Fixes part of #47.
