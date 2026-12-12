#!/usr/bin/env python3
"""Real-run proof for issue #34: a laptop thread moves to the cloud, one way.

The run is a real Star TUI in tmux (the Go core built from this branch), a
real repository clone with real uncommitted work, the real cloud API and a
real cloud turn. Nothing is mocked.

Flow:
  1. Clone this branch into a laptop directory and dirty it: one modified
     tracked file, two untracked files, one deleted tracked file.
  2. Start Star in that tree and take one local turn.
  3. Type /cloud. Star publishes the tree and records the move.
  4. Ask a cloud question that can only be answered by (a) the earlier
     turn and (b) the dirty tree the laptop actually had.
  5. Capture every screen, the stored messages and the transport branch.

Usage: python3 artifacts/cloud-one-way/run_proof.py <star-core> <out-dir>
"""

from __future__ import annotations

import glob
import hashlib
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
import time
import urllib.request

REPO = "/workspace/chats/d3f53756ae9014e8fe6462fa"
BASE = os.environ.get("DECA_AGENT_API_BASE_URL", "https://api.genlabs.dev")
MODEL = os.environ.get("CLOUD_DEMO_MODEL", "deca-2.6-pro")
MODEL_BASE = BASE + "/deca/v1"
TMUX = ["tmux", "-L", "starproof"]
TARGET = "proof"
STARTED = time.time()

LOCAL_PROMPT = "In one short sentence: what kind of project is this? Do not read any files."
CLOUD_PROMPT = (
    "Three things, in order. (1) Repeat my first request in this thread word for word. "
    "(2) Read the untracked file proof-cloud/codeword.txt and tell me the word it holds. "
    "(3) Name the tracked file I deleted from the working tree. "
    "Use the files in your working directory, not git history."
)


def enroll() -> str:
    signals = {
        "machine_id": "star-cloud-oneway-proof",
        "host_id": "star-cloud-oneway-proof",
        "hostname": "star-cloud-oneway-proof",
        "cpu": "star-cloud-oneway-proof",
        "os": "linux",
    }
    req = urllib.request.Request(
        BASE + "/deca/v1/opencode/enroll",
        data=json.dumps({"signals": signals}).encode(),
        method="POST",
    )
    req.add_header("Content-Type", "application/json")
    req.add_header("User-Agent", "star-cloud-probe")
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.loads(resp.read())["api_key"]


def prepare_tree(work: str) -> None:
    if os.path.exists(work):
        shutil.rmtree(work)
    os.makedirs(work, exist_ok=True)
    token = os.environ.get("GITHUB_TOKEN", "")
    helper = "!f() { echo username=x-access-token; echo password=$GH_TOKEN; }; f"
    git_env = {**os.environ, "GH_TOKEN": token, "GIT_TERMINAL_PROMPT": "0"}

    def git(*args: str) -> subprocess.CompletedProcess:
        return subprocess.run(
            ["git", "-C", work, *args], check=True, timeout=300,
            capture_output=True, text=True, env=git_env,
        )

    subprocess.run(["git", "init", "--quiet", work], check=True)
    git("remote", "add", "origin", "https://github.com/GenLabsAI/star.git")
    git("-c", "credential.helper=" + helper, "fetch", "--quiet", "origin",
        "refs/heads/feat/cloud-one-way")
    git("checkout", "--quiet", "-B", "feat/cloud-one-way", "FETCH_HEAD")

    with open(os.path.join(work, "README.md"), "a") as fh:
        fh.write("\n<!-- laptop edit, never committed: moved to the cloud -->\n")
    os.makedirs(os.path.join(work, "proof-cloud"), exist_ok=True)
    with open(os.path.join(work, "proof-cloud", "codeword.txt"), "w") as fh:
        fh.write("PLUMERIA-9F3C\n")
    with open(os.path.join(work, "proof-cloud", "notes.md"), "w") as fh:
        fh.write("Untracked notes that exist only in the laptop tree.\n")
    os.remove(os.path.join(work, "news", "less-noise.md"))


def write_config(config_dir: str, key: str) -> None:
    os.makedirs(config_dir, exist_ok=True)
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {
            "deca": {
                "name": "Deca",
                "type": "openai-compat",
                "base_url": MODEL_BASE,
                "api_key": key,
                "models": [{"id": MODEL, "context_window": 200000, "name": "Deca"}],
            },
        },
        "models": {
            "large": {"provider": "deca", "model": MODEL},
            "small": {"provider": "deca", "model": MODEL},
        },
    }
    path = os.path.join(config_dir, "crush.json")
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as fh:
        json.dump(cfg, fh)


def message_dump(work: str, data_dir: str) -> str:
    paths = glob.glob(os.path.join(work, ".crush", "*.db")) + glob.glob(
        os.path.join(data_dir, "*.db")
    )
    if not paths:
        return "no database found"
    out = [f"database {paths[0]}"]
    conn = sqlite3.connect(paths[0])
    try:
        rows = conn.execute(
            "select session_id, role, parts from messages order by created_at, rowid"
        ).fetchall()
    finally:
        conn.close()
    for session_id, role, parts in rows:
        try:
            decoded = json.loads(parts)
        except (TypeError, ValueError):
            decoded = []
        texts = []
        for part in decoded if isinstance(decoded, list) else []:
            data = part.get("data", {}) if isinstance(part, dict) else {}
            kind = part.get("type") if isinstance(part, dict) else None
            if kind == "text":
                texts.append(data.get("text", ""))
            elif kind == "tool_call":
                texts.append("[tool call] " + str(data.get("name")) + " " + str(data.get("input")))
            elif kind == "tool_result":
                texts.append("[tool_result] " + str(data.get("name")) + ": " + str(data.get("content"))[:800])
        out.append(f"SESSION {session_id}\n{role}: " + "\n".join(texts))
    return "\n".join(out)


def main() -> None:
    binary = os.path.abspath(sys.argv[1])
    out_dir = os.path.abspath(sys.argv[2])
    home = os.path.join(out_dir, "home")
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    work = os.path.join(home, "work", "star")
    for d in (config_dir, data_dir, os.path.join(home, "work")):
        os.makedirs(d, exist_ok=True)

    key = enroll()
    write_config(config_dir, key)
    prepare_tree(work)

    status_before = subprocess.run(
        ["git", "-C", work, "status", "--porcelain=v1", "--untracked-files=all"],
        capture_output=True, text=True, check=True,
    ).stdout
    head = subprocess.run(
        ["git", "-C", work, "rev-parse", "HEAD"], capture_output=True, text=True, check=True
    ).stdout.strip()

    log = open(os.path.join(out_dir, "run.txt"), "w")

    def note(line: str) -> None:
        log.write(line + "\n")
        log.flush()

    def frame(name: str) -> None:
        view = capture()
        log.write(f"\n=== screen: {name} (t={time.time() - STARTED:.1f}s) ===\n{view}\n")
        log.flush()
        with open(os.path.join(out_dir, f"frame-{name}.txt"), "w") as fh:
            fh.write(view + "\n")

    def capture() -> str:
        p = subprocess.run(
            TMUX + ["capture-pane", "-p", "-t", TARGET],
            capture_output=True, text=True,
        )
        return p.stdout.rstrip()

    def send(text: str) -> None:
        subprocess.run(TMUX + ["send-keys", "-t", TARGET, "-l", text], check=True)
        time.sleep(0.2)
        subprocess.run(TMUX + ["send-keys", "-t", TARGET, "Enter"], check=True)

    note("=== laptop tree before the move (git status --porcelain) ===")
    note(status_before)
    note("HEAD " + head)

    os.environ.update({
        "HOME": home,
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CRUSH_GLOBAL_CONFIG": config_dir,
        "CRUSH_GLOBAL_DATA": data_dir,
        "DECA_AGENT_API_BASE_URL": BASE,
        "DECA_API_KEY": key,
        "DECA_MODEL": MODEL,
        "DECA_MODEL_BASE_URL": MODEL_BASE,
        "DECA_MODEL_API_KEY": key,
    })
    if os.environ.get("GITHUB_TOKEN"):
        os.environ["DECA_GIT_TOKEN"] = os.environ["GITHUB_TOKEN"]

    subprocess.run(TMUX + ["kill-server"], capture_output=True)
    subprocess.run(
        TMUX + ["new-session", "-d", "-s", TARGET, "-x", "140", "-y", "45",
                "-c", work, binary, "--debug"],
        check=True,
    )

    def wait_quiet(seconds: int, budget: float) -> None:
        deadline = time.time() + budget
        last = ""
        stable_since = time.time()
        while time.time() < deadline:
            time.sleep(2)
            view = capture()
            if view != last:
                last = view
                stable_since = time.time()
            elif time.time() - stable_since > seconds and "esc to interrupt" not in view:
                return

    def wait_for(pattern: str, budget: float) -> bool:
        deadline = time.time() + budget
        while time.time() < deadline:
            time.sleep(2)
            if re.search(pattern, capture()):
                return True
        return False

    if not wait_for(r"Ready[!?.]|Ready for instructions", 120):
        note("Star never reached a ready composer")
        frame("01-no-ready")
        return
    note(f"t={time.time() - STARTED:.0f}s composer ready")
    frame("01-laptop-tree")

    send(LOCAL_PROMPT)
    note(f"t={time.time() - STARTED:.0f}s local turn submitted")
    wait_quiet(8, 300)
    frame("02-local-turn-done")

    send("/cloud move")
    note(f"t={time.time() - STARTED:.0f}s /cloud submitted")
    moved = wait_for(r"moved to the cloud|Could not move|CLOUD", 600)
    note(f"t={time.time() - STARTED:.0f}s moved={moved}")
    frame("03-moved-to-cloud")

    send(CLOUD_PROMPT)
    note(f"t={time.time() - STARTED:.0f}s cloud prompt submitted")
    answered = wait_for(r"PLUMERIA|less-noise|no such file|can't|cannot", 900)
    note(f"t={time.time() - STARTED:.0f}s cloud answered={answered}")
    wait_quiet(12, 240)
    frame("04-cloud-turn")
    note(f"t={time.time() - STARTED:.0f}s cloud turn ended")

    with open(os.path.join(out_dir, "messages.txt"), "w") as fh:
        fh.write(message_dump(work, data_dir))
    branches = subprocess.run(
        ["git", "-C", work, "ls-remote", "--heads", "origin", "star/handoff/*"],
        capture_output=True, text=True, env={**os.environ, "GH_TOKEN": os.environ.get("GITHUB_TOKEN", "")},
    ).stdout
    with open(os.path.join(out_dir, "handoff-branches.txt"), "w") as fh:
        fh.write(branches)
    subprocess.run(TMUX + ["kill-server"], capture_output=True)
    log.close()
    print("wrote", out_dir, "moved=", moved)


if __name__ == "__main__":
    main()
