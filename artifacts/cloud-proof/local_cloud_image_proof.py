"""End to end: real ACP bridge, real model, real TUI, one picture.

Runs the unsealed (and patched) harness bridge as the cloud runner on
this machine, behind the mock relay API, and drives the real Star TUI
with a real Deca model. The agent is asked to open a screenshot with its
`view` tool and mention it in its reply; the bridge turns that read into
a canonical ACP image block, and Star saves it and links the Markdown
reference to the local file.

Usage: python3 local_cloud_image_proof.py <star-binary> <bridge.py> <out-dir>
"""

from __future__ import annotations

import fcntl
import hashlib
import json
import os
import pty
import re
import select
import shutil
import signal
import socket
import sqlite3
import struct
import subprocess
import sys
import termios
import time
import urllib.request

import pyte

from termrender import PyteFeed

HERE = os.path.dirname(os.path.abspath(__file__))
FOOTER = re.compile(r"\bin \d+m?\d+s\b")
API = "https://api.genlabs.dev"


def system_python() -> str:
    for candidate in ("/usr/bin/python3", "/usr/local/bin/python3", shutil.which("python3") or ""):
        if candidate and os.path.exists(candidate):
            probe = subprocess.run([candidate, "-c", "import aiohttp, websockets, requests"], capture_output=True)
            if probe.returncode == 0:
                return candidate
    raise RuntimeError("no python3 with aiohttp+websockets+requests")


def enroll() -> str:
    signals = {"machine_id": "star-local-bridge", "host_id": "star-local-bridge",
               "hostname": "star-local-bridge", "cpu": "star-local-bridge", "os": "linux"}
    req = urllib.request.Request(API + "/deca/v1/opencode/enroll",
                                 data=json.dumps({"signals": signals}).encode(), method="POST")
    req.add_header("Content-Type", "application/json")
    req.add_header("User-Agent", "star-cloud-probe")
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.loads(resp.read())["api_key"]


def wait_port(port: int, deadline: float = 25.0) -> None:
    end = time.time() + deadline
    while time.time() < end:
        with socket.socket() as s:
            s.settimeout(0.5)
            if s.connect_ex(("127.0.0.1", port)) == 0:
                return
        time.sleep(0.2)
    raise RuntimeError(f"mock API did not listen on {port}")


def main() -> int:
    star, bridge, out_dir = sys.argv[1], sys.argv[2], sys.argv[3]
    os.makedirs(out_dir, exist_ok=True)

    port = 8953
    home = os.path.join(os.path.dirname(out_dir), os.path.basename(out_dir) + "-home")
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    cloud_cwd = os.path.join(home, "cloud-machine")
    for d in (config_dir, data_dir, cloud_cwd):
        os.makedirs(d, exist_ok=True)

    hero = os.path.join(HERE, "hero", "hero.png")
    shot = os.path.join(cloud_cwd, "hero.png")
    shutil.copyfile(hero, shot)

    key = enroll()
    model = os.environ.get("CLOUD_DEMO_MODEL", "deca-2.6-mini")
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {"deca": {
            "name": "Deca", "type": "openai", "base_url": API + "/deca/v1",
            "api_key": key, "models": [{"id": model, "name": "Deca Mini", "context_window": 200000}],
        }},
        "models": {"large": {"provider": "deca", "model": model},
                   "small": {"provider": "deca", "model": model}},
    }
    cfg_path = os.path.join(config_dir, "crush.json")
    fd = os.open(cfg_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as fh:
        json.dump(cfg, fh)
    del key

    mock_log = open(os.path.join(out_dir, "mock.log"), "w")
    api = subprocess.Popen(
        [system_python(), os.path.join(HERE, "mock_cloud_acp.py"), str(port)],
        env={**os.environ, "ACP_BRIDGE": bridge, "ACP_CWD": cloud_cwd,
             "MOCK_USER_KEY": "user-secret", "MOCK_LATENCY_S": "0"},
        stdout=mock_log, stderr=subprocess.STDOUT,
    )
    wait_port(port)

    prompt = (f"Open the picture {shot} with the view tool, then reply with one line about "
              f"it and include ![My work]({shot}).")

    env = {
        **os.environ,
        "HOME": home,
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CRUSH_GLOBAL_CONFIG": config_dir,
        "CRUSH_GLOBAL_DATA": data_dir,
        "DECA_AGENT_API_BASE_URL": f"http://127.0.0.1:{port}",
        "DECA_API_KEY": "user-secret",
    }

    pid, pfd = pty.fork()
    if pid == 0:
        os.chdir(home)
        os.execve(star, [star, "--debug"], env)
        os._exit(127)
    fcntl.ioctl(pfd, termios.TIOCSWINSZ, struct.pack("HHHH", 45, 140, 0, 0))

    screen = pyte.Screen(140, 45)
    feed = PyteFeed(pyte.ByteStream(screen))
    stream = feed
    raw: list[bytes] = []

    def drain(seconds: float) -> bool:
        end = time.time() + seconds
        while time.time() < end:
            r, _, _ = select.select([pfd], [], [], 0.2)
            if not r:
                continue
            try:
                data = os.read(pfd, 65536)
            except OSError:
                return False
            if not data:
                return False
            raw.append(data)
            stream.feed(data)
        return True

    def render() -> str:
        return "\n".join(screen.display).rstrip()

    def send(text: str, pause: float = 1.0, per_char: float = 0.008):
        for ch in text:
            os.write(pfd, ch.encode())
            time.sleep(per_char)
        drain(pause)

    drain(10)
    send("/cloud", 1.5)
    os.write(pfd, b"\r")
    drain(2.0)
    os.write(pfd, b"\x1b")
    drain(1.0)
    send(prompt, 0.5)
    os.write(pfd, b"\r")

    started = time.time()
    deadline = started + 300
    final = ""
    while time.time() < deadline:
        if not drain(2):
            break
        final = render()
        if FOOTER.search(final):
            drain(2)
            final = render()
            break
    feed.flush()
    os.kill(pid, signal.SIGKILL)
    time.sleep(0.5)

    db = os.path.join(home, ".crush", "crush.db")
    texts = []
    if os.path.exists(db):
        conn = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
        for (parts,) in conn.execute("select parts from messages where role='assistant' order by created_at"):
            for part in json.loads(parts):
                if part["type"] == "text":
                    texts.append(part["data"]["text"])
    assistant = "\n".join(texts)

    link = re.search(r"\[[^\]]*\]\((file://[^)]+)\)", assistant)
    local = link.group(1).removeprefix("file://") if link else ""
    saved_sha = hashlib.sha256(open(local, "rb").read()).hexdigest() if local and os.path.exists(local) else ""
    source_sha = hashlib.sha256(open(hero, "rb").read()).hexdigest()
    hyperlink = re.search(rb"\x1b\]8;[^;]*;file://[^\x1b\x07]+", b"".join(raw)) is not None

    checks = [
        ("cloud agent opened an image, bridge sent an ACP image block",
         bool(local) and os.path.exists(local)),
        ("saved bytes identical to the picture on the cloud machine", saved_sha == source_sha != ""),
        ("reply's Markdown reference links the saved file", bool(link)),
        ("TUI renders the link as an OSC 8 hyperlink", hyperlink),
        ("no oversized-frame error in the transcript",
         "message too big" not in assistant and "message too big" not in final),
    ]

    proof = "\n".join([
        "=== LOCAL END TO END: bridge + model + TUI ===",
        f"star: {star}",
        f"bridge under test: {bridge}",
        f"model: {model} (Deca gateway, key enrolled at run time)",
        f"elapsed: {time.time() - started:.1f}s",
        "",
        "=== assistant text as stored ===",
        assistant.strip(),
        "",
        "=== final screen ===",
        final,
        "",
        "=== checks ===",
        *[f"[{'PASS' if ok else 'FAIL'}] {name}" for name, ok in checks],
        "",
    ])
    with open(os.path.join(out_dir, "local-bridge-image-proof.txt"), "w") as fh:
        fh.write(proof)
    with open(os.path.join(out_dir, "session.raw"), "wb") as fh:
        fh.write(b"".join(raw))
    print(proof)
    api.send_signal(signal.SIGTERM)
    return 0 if all(ok for _, ok in checks) else 1


if __name__ == "__main__":
    sys.exit(main())
