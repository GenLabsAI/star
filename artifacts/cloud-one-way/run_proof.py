#!/usr/bin/env python3
"""Real-run proof for issue #34: a laptop thread moves to the cloud, one way.

A real Star TUI (built from feat/cloud-one-way) in tmux, a real repository
clone with uncommitted work, the live GenLabs API and a real cloud runner.

Flow:
  1. Clone feat/cloud-one-way and dirty the tree: one modified tracked file,
     two untracked files, one deleted tracked file.
  2. Start Star and run three local turns: a secret code, a bash tool call,
     and a favorite color.
  3. Type /cloud. Star publishes the tree and records the move.
  4. Ask the cloud agent to recall all three earlier facts and read the
     dirty tree. The answer can only be right if the thread and tree moved.

Usage: python3 artifacts/cloud-one-way/run_proof.py <star-core> <out-dir>
"""

from __future__ import annotations

import glob
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
import time
import urllib.request

BASE = os.environ.get("DECA_AGENT_API_BASE_URL", "https://api.genlabs.dev")
MODEL = os.environ.get("CLOUD_DEMO_MODEL", "deca-2.6-mini")
MODEL_BASE = BASE + "/deca/v1"
TMUX = ["tmux", "-L", "proof34"]
TARGET = "proof"
STARTED = time.time()

LOCAL_PROMPTS = [
    "Remember the secret code MANGO-34. Reply with exactly OK.",
    "Run echo LOCAL-TOOL-34 with the bash tool and reply with its output only.",
    "Remember my favorite color is cobalt. Reply with exactly NOTED.",
]
CLOUD_PROMPT = (
    "Earlier in this thread I gave you a secret code, a local bash output, "
    "and my favorite color. Also read the untracked file proof-cloud/codeword.txt "
    "in your working directory and name the tracked file I deleted from the tree. "
    "Reply with all of those values and the word RECALLED."
)


def enroll() -> str:
    signals = {
        "machine_id": "star-cloud-oneway-proof-34",
        "host_id": "star-cloud-oneway-proof-34",
        "hostname": "star-cloud-oneway-proof-34",
        "cpu": "star-cloud-oneway-proof-34",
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


def db_path(work: str, data_dir: str) -> str:
    paths = glob.glob(os.path.join(work, ".crush", "*.db")) + glob.glob(
        os.path.join(data_dir, "*.db")
    )
    return paths[0] if paths else ""


def dump_messages(work: str, data_dir: str) -> str:
    path = db_path(work, data_dir)
    if not path:
        return "no database found"
    out = [f"database {path}"]
    conn = sqlite3.connect(path)
    try:
        rows = conn.execute(
            "select session_id, role, parts from messages order by created_at, rowid"
        ).fetchall()
        out.append("=== messages ===")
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
        try:
            rt = conn.execute(
                "select session_id, where_, handoff_id, cloud_session_id, state from session_runtime"
            ).fetchall()
            out.append("=== session_runtime ===")
            out.append(str(rt))
        except sqlite3.Error as exc:
            out.append(f"session_runtime unavailable: {exc}")
    finally:
        conn.close()
    return "\n".join(out)


def main() -> None:
    binary = os.path.abspath(sys.argv[1])
    out_dir = os.path.abspath(sys.argv[2])
    os.makedirs(out_dir, exist_ok=True)
    home = "/tmp/star-proof-34-home"
    shutil.rmtree(home, ignore_errors=True)
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    work = os.path.join(home, "work", "star")
    for d in (config_dir, data_dir, os.path.join(home, "work")):
        os.makedirs(d, exist_ok=True)

    account_key = os.environ.get("DECA_API_KEY", "")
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
        stamp = time.strftime("%H:%M:%S")
        text = f"[{stamp}] {line}"
        print(text, flush=True)
        log.write(text + "\n")
        log.flush()

    def capture() -> str:
        p = subprocess.run(
            TMUX + ["capture-pane", "-p", "-t", TARGET],
            capture_output=True, text=True,
        )
        return p.stdout.rstrip()

    def frame(name: str) -> None:
        view = capture()
        log.write(f"\n=== screen: {name} (t={time.time() - STARTED:.1f}s) ===\n{view}\n")
        log.flush()
        with open(os.path.join(out_dir, f"frame-{name}.txt"), "w") as fh:
            fh.write(view + "\n")

    def send(text: str) -> None:
        subprocess.run(TMUX + ["send-keys", "-t", TARGET, "-l", text], check=True)
        time.sleep(0.3)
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
        "DECA_API_KEY": account_key or key,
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

    def wait_for(pattern: str, budget: float, interval: float = 1.0):
        deadline = time.time() + budget
        while time.time() < deadline:
            view = capture()
            if re.search(pattern, view):
                return view
            time.sleep(interval)
        return None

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
            elif time.time() - stable_since > seconds and "Working!" not in view:
                return

    def done_count(view: str) -> int:
        return view.count("via Deca in ")

    ready = None
    deadline = time.time() + 120
    while time.time() < deadline:
        view = capture()
        if "Would you like to initialize this project?" in view:
            subprocess.run(TMUX + ["send-keys", "-t", TARGET, "Right"], check=False)
            time.sleep(0.3)
            subprocess.run(TMUX + ["send-keys", "-t", TARGET, "Enter"], check=False)
            time.sleep(1.0)
            continue
        if re.search(r"Ready[!?.]|Ready for instructions", view):
            ready = view
            break
        time.sleep(1.0)
    if not ready:
        note("Star never reached a ready composer")
        frame("01-no-ready")
        return
    note(f"t={time.time() - STARTED:.0f}s composer ready")
    frame("01-laptop-tree")

    for i, prompt in enumerate(LOCAL_PROMPTS, start=1):
        send(prompt)
        note(f"t={time.time() - STARTED:.0f}s local turn {i} submitted")
        ok = None
        deadline = time.time() + 180
        while time.time() < deadline:
            view = capture()
            if done_count(view) >= i and "Working" not in view:
                ok = view
                break
            time.sleep(1.0)
        note(f"t={time.time() - STARTED:.0f}s local turn {i} answered={bool(ok)}")
        if not ok:
            frame(f"0{i + 1}-local-turn-{i}-timeout")
            return
        time.sleep(2)
        frame(f"0{i + 1}-local-turn-{i}")

    send("/cloud")
    note(f"t={time.time() - STARTED:.0f}s /cloud submitted")
    moved = wait_for(r"moved to the cloud|Could not move", 600, interval=0.5)
    note(f"t={time.time() - STARTED:.0f}s moved={bool(moved)}")
    frame("05-moved-to-cloud")
    # The command palette can remain open after /cloud; close it so the
    # next prompt goes to the composer, not the filter.
    for _ in range(5):
        if "Commands" not in capture():
            break
        subprocess.run(TMUX + ["send-keys", "-t", TARGET, "Escape"], check=False)
        time.sleep(1.0)
    if not moved:
        return

    send(CLOUD_PROMPT)
    note(f"t={time.time() - STARTED:.0f}s cloud prompt submitted")
    answered = None
    deadline = time.time() + 900
    while time.time() < deadline:
        view = capture()
        if re.search(r"RECALLED(?![A-Za-z])", view) and "Cloud work is ready" in view:
            answered = view
            break
        time.sleep(2.0)
    note(f"t={time.time() - STARTED:.0f}s cloud answer appeared={bool(answered)}")
    if answered:
        time.sleep(3)
    frame("06-cloud-answer")
    note(f"t={time.time() - STARTED:.0f}s cloud turn ended")

    with open(os.path.join(out_dir, "messages.txt"), "w") as fh:
        fh.write(dump_messages(work, data_dir))
    branches = subprocess.run(
        ["git", "-C", work, "ls-remote", "--heads", "origin", "star/handoff/*"],
        capture_output=True, text=True,
        env={**os.environ, "GH_TOKEN": os.environ.get("GITHUB_TOKEN", "")},
    ).stdout
    with open(os.path.join(out_dir, "handoff-branches.txt"), "w") as fh:
        fh.write(branches)
    subprocess.run(TMUX + ["kill-server"], capture_output=True)
    log.close()
    print("wrote", out_dir, "moved=", bool(moved), "answered=", bool(answered))


if __name__ == "__main__":
    main()
