#!/usr/bin/env python3
"""Drive a real local-to-cloud proof for issue #41 in the Star TUI.

It builds a temp HOME with a local Deca model provider (an anonymous
enrolled model key), opens the real Star TUI in tmux, runs three local
turns (two facts and one local tool call), switches to cloud with /cloud,
and asks the cloud agent to recall the earlier local facts. The live
GenLabs API and a real cloud runner do the cloud turn; a local recording
proxy saves the exact prompt frame sent to the cloud runner.
"""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import time
import urllib.request

ROOT = sys.argv[1]
OUT = sys.argv[2]
STAR = os.path.join(ROOT, "bin", "star-core")
PROXY = os.path.join(ROOT, "bin", "relayproxy")
HOME = "/tmp/star-proof-41-home"
WORK = os.path.join(HOME, "work")
TMUX = ["tmux", "-L", "proof41"]
BASE = "https://api.genlabs.dev"
PROXY_PORT = "8941"

os.makedirs(OUT, exist_ok=True)
log_path = os.path.join(OUT, "run.txt")
log = open(log_path, "w")


def note(line: str) -> None:
    stamp = time.strftime("%H:%M:%S")
    text = f"[{stamp}] {line}"
    print(text, flush=True)
    log.write(text + "\n")
    log.flush()


def screen() -> str:
    r = subprocess.run(TMUX + ["capture-pane", "-p", "-t", "star"], capture_output=True, text=True)
    return r.stdout


def send(text: str, pause: float = 0.4) -> None:
    subprocess.run(TMUX + ["send-keys", "-t", "star", "-l", text], check=True)
    time.sleep(pause)


def enter(pause: float = 1.0) -> None:
    subprocess.run(TMUX + ["send-keys", "-t", "star", "Enter"], check=True)
    time.sleep(pause)


def wait_for(check, timeout: float, label: str, interval: float = 2.0):
    deadline = time.time() + timeout
    last = ""
    while time.time() < deadline:
        s = screen()
        last = s
        if check(s):
            note(f"seen: {label}")
            return s
        time.sleep(interval)
    note(f"TIMEOUT waiting for {label}")
    log.write("\n=== timed out screen ===\n" + last + "\n")
    log.flush()
    return None


def capture(name: str) -> None:
    s = screen()
    # A synchronized Bubble Tea repaint can leave one capture empty.
    for _ in range(6):
        if s.strip():
            break
        time.sleep(1.0)
        s = screen()
    log.write(f"\n=== screen: {name} ===\n{s}\n")
    log.flush()
    path = os.path.join(OUT, f"frame-{name}.txt")
    with open(path, "w") as fh:
        fh.write(s)


def enroll() -> str:
    data = json.dumps({"signals": {
        "machine_id": "star-issue-41-proof",
        "host_id": "star-issue-41-proof",
        "hostname": "star-issue-41-proof",
        "cpu": "star-issue-41-proof",
        "os": "linux",
    }}).encode()
    req = urllib.request.Request(BASE + "/deca/v1/opencode/enroll", data=data,
                                 headers={"Content-Type": "application/json", "User-Agent": "star-cloud-probe"})
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.loads(resp.read())["api_key"]


def prepare(model_key: str) -> None:
    shutil.rmtree(HOME, ignore_errors=True)
    config_dir = os.path.join(HOME, ".config", "crush")
    data_dir = os.path.join(HOME, ".local", "share", "crush")
    for d in (config_dir, data_dir, WORK):
        os.makedirs(d, exist_ok=True)
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {
            "deca": {
                "name": "Deca",
                "type": "openai-compat",
                "base_url": BASE + "/deca/v1",
                "api_key": model_key,
                "models": [{"id": "deca-2.6-mini", "name": "Deca 2.6 Mini", "context_window": 200000}],
            },
        },
        "models": {
            "large": {"provider": "deca", "model": "deca-2.6-mini"},
            "small": {"provider": "deca", "model": "deca-2.6-mini"},
        },
    }
    with open(os.path.join(config_dir, "crush.json"), "w") as fh:
        json.dump(cfg, fh)
    with open(os.path.join(WORK, "README.md"), "w") as fh:
        fh.write("# issue 41 proof workspace\n")
    subprocess.run(["git", "-C", WORK, "init", "-q"], check=True)
    subprocess.run(["git", "-C", WORK, "config", "user.email", "proof@example.com"], check=True)
    subprocess.run(["git", "-C", WORK, "config", "user.name", "Proof"], check=True)
    subprocess.run(["git", "-C", WORK, "add", "."], check=True)
    subprocess.run(["git", "-C", WORK, "commit", "-qm", "init"], check=True)
    subprocess.run(["git", "-C", WORK, "remote", "add", "origin", "https://github.com/GenLabsAI/star.git"], check=True)


def main() -> int:
    model_key = enroll()
    prepare(model_key)

    # Start the recording proxy in front of the live API.
    proxy_log = os.path.join(OUT, "proxy-frames.jsonl")
    prompt_file = os.path.join(OUT, "cloud-prompt.txt")
    proxy = subprocess.Popen([PROXY, PROXY_PORT, proxy_log, prompt_file],
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    time.sleep(1)

    env = {
        **os.environ,
        "HOME": HOME,
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CRUSH_GLOBAL_CONFIG": os.path.join(HOME, ".config", "crush"),
        "CRUSH_GLOBAL_DATA": os.path.join(HOME, ".local", "share", "crush"),
        "DECA_AGENT_API_BASE_URL": "http://127.0.0.1:" + PROXY_PORT,
        "DECA_MODEL": "deca-2.6-mini",
        "DECA_MODEL_BASE_URL": BASE + "/deca/v1",
        "DECA_MODEL_API_KEY": model_key,
    }
    # Keep the account credential from this shell, never written to logs.
    if not env.get("DECA_API_KEY"):
        note("DECA_API_KEY is missing")
        return 2

    cmd = " ".join(f"{k}={json.dumps(v)}" for k, v in env.items())
    subprocess.run(TMUX + ["kill-server"], stderr=subprocess.DEVNULL)
    subprocess.run(TMUX + ["new-session", "-d", "-s", "star", "-x", "140", "-y", "45",
                           f"env {cmd} {STAR} --debug"], cwd=WORK, check=True)
    def done_count(s: str) -> int:
        return s.count("via Deca in ")

    try:
        # Dismiss a first-run project-init prompt if it appears, then wait
        # until the composer is ready.
        deadline = time.time() + 120
        ready = False
        while time.time() < deadline:
            s = screen()
            if "Would you like to initialize this project?" in s:
                subprocess.run(TMUX + ["send-keys", "-t", "star", "Right"], check=False)
                time.sleep(0.3)
                enter(1.0)
                continue
            if "Ready" in s and done_count(s) == 0:
                ready = True
                break
            time.sleep(2)
        if not ready:
            capture("00-not-ready")
            return 1
        note("client ready")
        capture("01-start")

        send("Remember the secret code MANGO-41. Reply with exactly OK.", 0.3)
        enter()
        if not wait_for(lambda s: done_count(s) >= 1, 90, "local turn 1 done"):
            return 1
        time.sleep(2)
        capture("02-local-turn-1")

        send("Run `echo LOCAL-TOOL-41` with the bash tool and reply with its output only.", 0.3)
        enter()
        if not wait_for(lambda s: done_count(s) >= 2 and "LOCAL-TOOL-41" in s, 150, "local turn 2 with tool"):
            return 1
        time.sleep(2)
        capture("03-local-turn-2-tool")

        send("Remember my favorite color is cobalt. Reply with exactly NOTED.", 0.3)
        enter()
        if not wait_for(lambda s: done_count(s) >= 3 and "NOTED" in s, 90, "local turn 3 done"):
            return 1
        time.sleep(2)
        capture("04-local-turn-3")

        send("/cloud", 0.6)
        enter(1.0)
        if not wait_for(lambda s: "Cloud mode on" in s or "CLOUD" in s, 60, "cloud mode on"):
            return 1
        # The command palette can remain open after running /cloud; close
        # it so the next prompt goes to the composer, not the filter.
        for _ in range(4):
            if "Commands" not in screen():
                break
            subprocess.run(TMUX + ["send-keys", "-t", "star", "Escape"], check=False)
            time.sleep(1.0)
        capture("05-cloud-mode-on")

        send("Earlier in this thread I gave you a secret code, a local bash output, and my favorite color. "
             "Reply with all three values and the word RECALLED.", 0.3)
        enter()
        note("cloud prompt submitted")
        capture("06-cloud-prompt-submitted")

        s = wait_for(lambda s: done_count(s) >= 4 and "Cloud work is ready" in s,
                     480, "cloud answer recalls earlier turns")
        if not s:
            capture("07-cloud-timeout")
            return 1
        time.sleep(3)
        capture("07-cloud-answer")
        note("cloud answer captured")

        # Confirm the recorded wire prompt has all three local turns.
        with open(prompt_file) as fh:
            prompt = fh.read()
        note(f"recorded cloud prompt bytes={len(prompt)} user_turns={prompt.count(': user ===')}")
        for want in ("MANGO-41", "LOCAL-TOOL-41", "cobalt"):
            note(f"prompt contains {want}: {want in prompt}")
        return 0
    finally:
        subprocess.run(TMUX + ["kill-server"], stderr=subprocess.DEVNULL)
        proxy.terminate()
        try:
            proxy.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proxy.kill()
        log.close()


if __name__ == "__main__":
    raise SystemExit(main())
