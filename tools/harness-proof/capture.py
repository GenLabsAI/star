"""Capture real Star TUI frames while the Claude Code harness runs a task.

This drives the built star core in a tmux pane at 140x45, turns on the
Claude Code harness through the command palette, sends a real task, and
saves the screen (ANSI plus plain text) at each step. ansi2grid.py turns
the ANSI frames into cell grids and artifacts/render_tui.py renders them
to PNGs.

Usage:
    python3 tools/harness-proof/capture.py <star-binary> <out-dir>

The harness is @agentclientprotocol/claude-agent-acp. It reads the model
credentials from the environment, exactly as it would on a user's machine.
"""

from __future__ import annotations

import os
import shutil
import subprocess
import sys
import time

SESSION = "star-harness-proof"
WIDTH, HEIGHT = 140, 45
PROMPT = (
    "Read greet.py, fix the bug so it prints Hello, world!, run it with "
    "python3, then tell me what you changed."
)


def tmux(*args: str) -> str:
    return subprocess.run(
        ["tmux", *args], check=True, capture_output=True, text=True
    ).stdout


def capture_frames(out_dir: str) -> str:
    return tmux("capture-pane", "-e", "-p", "-t", SESSION)


def save(out_dir: str, name: str, frames: dict[str, str]) -> None:
    ansi = capture_frames(out_dir)
    plain = tmux("capture-pane", "-p", "-t", SESSION)
    frames[name] = ansi
    with open(os.path.join(out_dir, f"frame-{name}.ansi"), "w") as fh:
        fh.write(ansi)
    with open(os.path.join(out_dir, f"frame-{name}.txt"), "w") as fh:
        fh.write(plain)


def wait_for(pattern: str, timeout: float) -> bool:
    end = time.time() + timeout
    while time.time() < end:
        if pattern in tmux("capture-pane", "-p", "-t", SESSION):
            return True
        time.sleep(1)
    return False


def send(*keys: str) -> None:
    tmux("send-keys", "-t", SESSION, *keys)


def main() -> None:
    binary = os.path.abspath(sys.argv[1])
    out_dir = os.path.abspath(sys.argv[2])
    work_dir = os.path.join(out_dir, "project")
    home = os.path.join(out_dir, "home")
    os.makedirs(work_dir, exist_ok=True)
    config_dir = os.path.join(home, ".config", "crush")
    os.makedirs(config_dir, exist_ok=True)
    with open(os.path.join(config_dir, "crush.json"), "w") as fh:
        fh.write(
            """{
  "options": {"disable_default_providers": true, "disable_notifications": true},
  "providers": {
    "deca": {
      "name": "Deca",
      "type": "completions",
      "base_url": "https://api.genlabs.dev/deca/v1",
      "api_key": "$DECA_API_KEY",
      "models": [{"id": "deca-2.6-pro", "name": "Deca 2.6 Pro", "context_window": 200000}]
    }
  },
  "models": {
    "large": {"provider": "deca", "model": "deca-2.6-pro"},
    "small": {"provider": "deca", "model": "deca-2.6-pro"}
  }
}
"""
        )
    with open(os.path.join(work_dir, "greet.py"), "w") as fh:
        fh.write(
            'def greet(name):\n'
            '    print("Hello, " + name)\n'
            '\n'
            '\n'
            'if __name__ == "__main__":\n'
            '    greet()\n'
        )

    data_dir = os.path.join(home, ".local", "share", "crush")
    shutil.rmtree(data_dir, ignore_errors=True)

    env = {
        "HOME": home,
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CRUSH_GLOBAL_CONFIG": config_dir,
        "CRUSH_GLOBAL_DATA": data_dir,
    }
    for key in (
        "PATH",
        "ANTHROPIC_BASE_URL",
        "ANTHROPIC_AUTH_TOKEN",
        "ANTHROPIC_MODEL",
        "ANTHROPIC_SMALL_FAST_MODEL",
        "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC",
        "DECA_API_KEY",
    ):
        if key in os.environ:
            env[key] = os.environ[key]

    subprocess.run(["tmux", "kill-session", "-t", SESSION], capture_output=True)
    quoted = " ".join(
        f"{key}={shlex_quote(value)}" for key, value in env.items()
    )
    tmux(
        "new-session",
        "-d",
        "-s",
        SESSION,
        "-x",
        str(WIDTH),
        "-y",
        str(HEIGHT),
        "-c",
        work_dir,
        f"env {quoted} {shlex_quote(binary)}",
    )

    frames: dict[str, str] = {}
    wait_for("Would you like to initialize", 30)
    save(out_dir, "01-first-run", frames)
    send("Right")
    time.sleep(0.3)
    send("Enter")
    wait_for("Ready!", 30)
    time.sleep(2)
    save(out_dir, "02-chat-ready", frames)

    send("/harness")
    time.sleep(1.5)
    save(out_dir, "03-command-palette", frames)
    send("Enter")
    time.sleep(1.5)
    send("Escape")
    time.sleep(1.0)
    save(out_dir, "04-harness-on", frames)

    for ch in PROMPT:
        send(ch)
        time.sleep(0.01)
    time.sleep(0.5)
    send("Enter")

    if wait_for("Permission Required", 120):
        save(out_dir, "05-permission", frames)
        send("Enter")
        time.sleep(2)

    saw_edit = False
    deadline = time.time() + 240
    while time.time() < deadline:
        view = tmux("capture-pane", "-p", "-t", SESSION)
        if "Permission Required" in view:
            save(out_dir, "05-permission", frames)
            send("Enter")
            time.sleep(2)
            continue
        if not saw_edit and "Edit " in view:
            save(out_dir, "06-tools", frames)
            saw_edit = True
        if "Done" in view and "harness turn running" not in view:
            break
        time.sleep(2)
    time.sleep(3)
    save(out_dir, "07-final", frames)
    print(f"captured {len(frames)} frames in {out_dir}: {', '.join(sorted(frames))}")


def shlex_quote(value: str) -> str:
    return "'" + value.replace("'", "'\\''") + "'"


if __name__ == "__main__":
    main()
