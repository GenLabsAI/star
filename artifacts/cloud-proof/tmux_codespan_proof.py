"""Prove the Star TUI renders inline code intact, in a real terminal.

The answer text of the 2026-12-03 cloud run lost its codespans in the
pyte-based proof capture: repo name, short SHA, file path and function
names all came back blank. That was the capture, not the app -- see
``termrender.py`` for the sentinel and the pyte bug.

This proof removes pyte from the equation for the screen check:

  * a mock cloud agent answers with a repo link, a nine-character SHA, a
    file path and function names, all inside codespans;
  * the released Star binary runs in a real tmux pane at 140x45, which
    is a terminal emulator, not a Python one;
  * ``tmux pipe-pane`` records the exact bytes the app wrote;
  * ``tmux capture-pane -p`` reads back the rendered screen, scrollback
    included.

Checks: every token appears with its exact characters in the rendered
pane; the raw stream still carries Star's one-cell codespan sentinel
(U+00A0 U+FE0E); and the same raw stream fed to pyte without the shim
loses the tokens, which is exactly the regression this proof guards.

Usage: python3 tmux_codespan_proof.py <star-binary> <out.txt>
"""

from __future__ import annotations

import json
import os
import re
import shlex
import shutil
import signal
import socket
import subprocess
import sys
import time

import pyte

from termrender import PyteFeed

HERE = os.path.dirname(os.path.abspath(__file__))
SOCKET = "codespan-proof"
SESSION = "star"
FOOTER = re.compile(r"\bin (?:\d+m)?\d+s\b")
PROMPT = "the password change is broken, fix it"
TOKENS = {
    "repo": "GenLabsAI/genlabsapi",
    "sha": "f6d87f58a",
    "path": "endpoints/app.py",
    "func1": "api_change_password",
    "func2": "check_password",
    "func3": "hash_password",
}


def tmux(*args: str, timeout: float = 20.0) -> str:
    out = subprocess.run(
        ["tmux", "-L", SOCKET, *args],
        capture_output=True, text=True, timeout=timeout,
    )
    if out.returncode != 0 and args[0] != "kill-server" and "no server running" not in out.stderr:
        raise RuntimeError(f"tmux {' '.join(args)}: {out.stderr.strip()}")
    return out.stdout


def system_python() -> str:
    for candidate in (sys.executable, "/usr/bin/python3", "/usr/local/bin/python3",
                      shutil.which("python3") or ""):
        if candidate and os.path.exists(candidate):
            probe = subprocess.run([candidate, "-c", "import aiohttp"], capture_output=True)
            if probe.returncode == 0:
                return candidate
    raise RuntimeError("no python3 with aiohttp")


def wait_port(port: int, deadline: float = 20.0) -> None:
    end = time.time() + deadline
    while time.time() < end:
        with socket.socket() as s:
            s.settimeout(0.5)
            if s.connect_ex(("127.0.0.1", port)) == 0:
                return
        time.sleep(0.2)
    raise RuntimeError(f"mock API did not listen on {port}")


def pane() -> str:
    return tmux("capture-pane", "-p", "-S", "-800", "-t", SESSION)


def wait_for(needle: str, deadline: float) -> bool:
    while time.time() < deadline:
        if needle in pane():
            return True
        time.sleep(0.3)
    return False


def send(text: str) -> None:
    tmux("send-keys", "-t", SESSION, "-l", text)
    tmux("send-keys", "-t", SESSION, "Enter")


def feed_pyte(raw: bytes, shim: bool) -> str:
    screen = pyte.Screen(140, 45)
    stream = pyte.ByteStream(screen)
    if shim:
        feed = PyteFeed(stream)
        feed.feed(raw)
        feed.flush()
    else:
        stream.feed(raw)
    return "\n".join(screen.display)


def main() -> int:
    star, out_path = sys.argv[1], sys.argv[2]
    # The Go core only hands the terminal over when the Rust launcher runs
    # it, so drive the launcher. Report the core version it will run; the
    # seeded ~/bin below pins the released v0.1.158 core instead of letting
    # a background update swap a different version in mid-proof.
    core = os.path.join(os.path.dirname(star), "star-core")
    if not os.path.exists(core):
        core = star
    version = subprocess.run([core, "--version"], capture_output=True, text=True,
                             timeout=30).stdout.strip()
    port = 8961
    home = "/tmp/codespan-proof/home"
    for sub in ("", ".config/crush", ".local/share/crush", "work"):
        os.makedirs(os.path.join(home, sub), exist_ok=True)
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    # The launcher installs the Go core under ~/bin and downloads it on a
    # fresh HOME. Reuse an existing install so the proof runs the released
    # core immediately instead of spending the first minute downloading.
    seed_bin = os.environ.get("STAR_SEED_BIN", "/tmp/genlabs-live-home3/bin")
    if os.path.isdir(seed_bin) and not os.path.exists(os.path.join(home, "bin")):
        os.symlink(seed_bin, os.path.join(home, "bin"))

    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {"deca": {
            "name": "Deca", "type": "openai",
            "base_url": f"http://127.0.0.1:{port}/deca/v1", "api_key": "user-secret",
            "models": [{"id": "deca-2.6-mini", "name": "Deca 2.6 Mini", "context_window": 200000}],
        }},
        "models": {"large": {"provider": "deca", "model": "deca-2.6-mini"},
                   "small": {"provider": "deca", "model": "deca-2.6-mini"}},
    }
    cfg_path = os.path.join(config_dir, "crush.json")
    fd = os.open(cfg_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as fh:
        json.dump(cfg, fh)

    mock_log = open("/tmp/codespan-proof/mock.log", "w")
    mock = subprocess.Popen(
        [system_python(), os.path.join(HERE, "mock_codespan_agent.py"), str(port)],
        stdout=mock_log, stderr=subprocess.STDOUT,
    )
    wait_port(port)

    tmux("kill-server")
    env = {
        **os.environ,
        "HOME": home,
        "COLORTERM": "truecolor",
        "CRUSH_GLOBAL_CONFIG": config_dir,
        "CRUSH_GLOBAL_DATA": data_dir,
        "DECA_AGENT_API_BASE_URL": f"http://127.0.0.1:{port}",
        "DECA_API_KEY": "user-secret",
    }
    cmd = shlex.join([star, "--debug"])
    tmux("new-session", "-d", "-s", SESSION, "-x", "140", "-y", "45",
         "-c", os.path.join(home, "work"),
         " ".join(f"{k}={shlex.quote(v)}" for k, v in env.items()) + " exec " + cmd)
    tmux("set-option", "-t", SESSION, "history-limit", "20000")

    raw_path = os.path.join(os.path.dirname(out_path), "codespan-session.raw")
    tmux("pipe-pane", "-O", "-t", SESSION, f"cat > {raw_path}")

    started = time.time()
    deadline = started + 180
    if not wait_for("New Session", deadline):
        print(pane())
        tmux("kill-server")
        mock.send_signal(signal.SIGTERM)
        return 1

    send("/cloud")
    time.sleep(1.2)
    tmux("send-keys", "-t", SESSION, "Escape")
    time.sleep(0.8)
    send(PROMPT)

    deadline = time.time() + 60
    screen = ""
    while time.time() < deadline:
        screen = pane()
        if FOOTER.search(screen) and all(t in screen for t in TOKENS.values()):
            break
        time.sleep(0.5)

    time.sleep(0.5)
    screen = pane()
    escaped = tmux("capture-pane", "-p", "-e", "-S", "-800", "-t", SESSION)
    tmux("pipe-pane", "-t", SESSION)
    tmux("kill-server")
    mock.send_signal(signal.SIGTERM)
    time.sleep(0.3)

    with open(raw_path, "rb") as fh:
        raw = fh.read()

    plain = feed_pyte(raw, shim=False)
    fixed = feed_pyte(raw, shim=True)
    sentinel = b"\xc2\xa0\xef\xb8\x8e"
    checks = [
        ("every codespan token renders in the tmux pane",
         all(t in screen for t in TOKENS.values())),
        ("repo name renders", TOKENS["repo"] in screen),
        ("nine-character commit SHA renders", TOKENS["sha"] in screen),
        ("file path renders", TOKENS["path"] in screen),
        ("function names render", all(TOKENS[k] in screen for k in ("func1", "func2", "func3"))),
        ("raw stream carries Star's one-cell codespan sentinel", sentinel in raw),
        ("raw stream carries the SHA", TOKENS["sha"].encode() in raw),
        ("pyte without the shim drops the codespan tokens (the old capture bug)",
         all(TOKENS[k] not in plain for k in ("sha", "path", "func1", "func2", "func3"))),
        ("pyte with the shim recovers every token",
         all(t in fixed for t in TOKENS.values())),
        ("turn reached its end-of-turn footer", bool(FOOTER.search(screen))),
    ]

    excerpt = screen
    proof = "\n".join([
        "=== INLINE CODE RENDERS IN THE STAR TUI ===",
        f"star: {version} (released core: {core})",
        f"terminal: tmux {SESSION}, 140x45 (real terminal emulator, not pyte)",
        f"agent: mock ACP agent streaming a repo link, 9-char SHA, path, functions",
        f"elapsed: {time.time() - started:.1f}s",
        "",
        "=== rendered pane (scrollback) ===",
        excerpt.strip(),
        "",
        "=== raw bytes around the SHA (from tmux pipe-pane) ===",
        repr(raw[raw.find(TOKENS['sha'].encode()) - 80: raw.find(TOKENS['sha'].encode()) + 80]),
        "",
        "=== pyte without the shim (what the old proof captured) ===",
        "\n".join(line.strip() for line in plain.splitlines()
                  if "Fixed and pushed" in line or "Root cause" in line),
        "",
        "=== checks ===",
        *[f"[{'PASS' if ok else 'FAIL'}] {name}" for name, ok in checks],
        "",
    ])
    with open(out_path, "w") as fh:
        fh.write(proof)
    with open(out_path + ".escaped", "w") as fh:
        fh.write(escaped)
    print(proof)
    return 0 if all(ok for _, ok in checks) else 1


if __name__ == "__main__":
    sys.exit(main())
