"""Prove the Claude Code harness keeps context across two prompts.

Runs the built star core in a tmux pane, turns on the Claude Code harness,
sends a first task that edits a file, then sends a second prompt that can
only be answered from memory of the first turn. Saves the screen at each
step.

Usage:
    python3 tools/harness-proof/capture_two_turns.py <star-binary> <out-dir>
"""

from __future__ import annotations

import os
import shutil
import subprocess
import sys
import time

SESSION = "star-harness-two-turns"
WIDTH, HEIGHT = 140, 45
FIRST = (
    "Read greet.py, fix the bug so it prints Hello, world!, and run it with "
    "python3. Then tell me what you changed."
)
SECOND = (
    "Without reading any file or running any command, tell me in one short "
    "sentence: which file did you change, and what does it print now?"
)


def tmux(*args: str) -> str:
    return subprocess.run(
        ["tmux", *args], check=True, capture_output=True, text=True
    ).stdout


def view() -> str:
    return tmux("capture-pane", "-p", "-t", SESSION)


def save(out_dir: str, name: str) -> None:
    with open(os.path.join(out_dir, f"frame-{name}.ansi"), "w") as fh:
        fh.write(tmux("capture-pane", "-e", "-p", "-t", SESSION))
    with open(os.path.join(out_dir, f"frame-{name}.txt"), "w") as fh:
        fh.write(view())


def wait_for(pattern: str, timeout: float) -> bool:
    end = time.time() + timeout
    while time.time() < end:
        if pattern in view():
            return True
        time.sleep(1)
    return False


def wait_idle(timeout: float) -> bool:
    """Wait until the harness turn stops running."""
    end = time.time() + timeout
    time.sleep(3)
    while time.time() < end:
        current = view()
        if "harness turn running" not in current and "Thinking" not in current:
            return True
        time.sleep(2)
    return False


def send(*keys: str) -> None:
    tmux("send-keys", "-t", SESSION, *keys)


def type_text(text: str) -> None:
    for ch in text:
        send(ch.replace(";", "\\;"))
        time.sleep(0.01)


def quote(value: str) -> str:
    return "'" + value.replace("'", "'\\''") + "'"


def allow_permissions(done: list[str]) -> None:
    end = time.time() + 180
    while time.time() < end:
        if "Permission Required" in view():
            send("Enter")
            time.sleep(2)
            continue
        if "harness turn running" not in view():
            return
        time.sleep(1)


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
    quoted = " ".join(f"{k}={quote(v)}" for k, v in env.items())
    tmux(
        "new-session", "-d", "-s", SESSION, "-x", str(WIDTH), "-y", str(HEIGHT),
        "-c", work_dir, f"env {quoted} {quote(binary)}",
    )

    wait_for("Would you like to initialize", 30)
    send("Right")
    time.sleep(0.3)
    send("Enter")
    wait_for("Ready!", 30)
    time.sleep(2)

    send("/harness")
    time.sleep(1.5)
    send("Enter")
    time.sleep(1.5)
    send("Escape")
    time.sleep(1.0)
    save(out_dir, "01-harness-on")

    type_text(FIRST)
    time.sleep(0.5)
    send("Enter")
    if wait_for("Permission Required", 120):
        save(out_dir, "02-permission")
    allow_permissions([])
    wait_idle(240)
    time.sleep(2)
    save(out_dir, "03-turn-one-done")

    type_text(SECOND)
    time.sleep(0.5)
    send("Enter")
    if wait_for("Permission Required", 20):
        send("Enter")
    wait_idle(180)
    time.sleep(3)
    save(out_dir, "04-turn-two-done")
    print("captured two turns in", out_dir)


if __name__ == "__main__":
    main()
