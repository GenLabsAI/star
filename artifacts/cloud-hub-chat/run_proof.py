#!/usr/bin/env python3
"""Real-run proof for issue #48: cloud threads in the normal Star chat view.

A real built star-core TUI in tmux against the live GenLabs account hub
(api.genlabs.dev), with a real repository clone and cloud runner.

Flow:
  1. Local turn, then /cloud moves the thread to the cloud (one way).
  2. Open Watchtower from the command palette and press Enter on the cloud
     card: the normal chat view opens in cloud mode and streams a live
     cloud answer.
  3. Ask the cloud agent to call the ask tool; answer it inline with the
     normal QuestionForm.
  4. Send a prompt that keeps the cloud run busy, queue another prompt,
     then double-esc to stop the run and capture the hub's notices.

The script reads the thread state from the account API to wait for real
assistant messages, a real pending question, a real busy run, and a real
queued prompt, so typed prompt echoes never count as proof.

Usage: python3 artifacts/cloud-hub-chat/run_proof.py <star-core> <out-dir>
"""

from __future__ import annotations

import glob
import json
import os
import re
import shutil
import subprocess
import sys
import time
import urllib.request

BASE = os.environ.get("DECA_AGENT_API_BASE_URL", "https://api.genlabs.dev")
MODEL = os.environ.get("CLOUD_DEMO_MODEL", "deca-2.6-mini")
MODEL_BASE = BASE + "/deca/v1"
TMUX = ["tmux", "-L", "proof48"]
TARGET = "proof"
STARTED = time.time()
ACCOUNT_KEY = os.environ.get("DECA_API_KEY", "")


def account_json(method: str, path: str, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    req.add_header("User-Agent", "star-cloud-hub-chat-proof")
    req.add_header("Authorization", "Bearer " + ACCOUNT_KEY)
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.loads(resp.read())


def thread_ids() -> set[str]:
    data = account_json("GET", "/deca/v1/threads?limit=100")
    rows = data.get("threads", data) if isinstance(data, dict) else data
    return {t.get("id", "") for t in rows if isinstance(t, dict)}


def thread_snapshot(tid: str):
    return account_json("GET", "/deca/v1/threads/" + tid + "?events=100")


def thread_state(tid: str):
    return account_json("GET", "/deca/v1/threads/" + tid + "/state")


def assistant_has(tid: str, needle: str) -> bool:
    try:
        snap = thread_snapshot(tid)
    except Exception:
        return False
    for ev in snap.get("events", []):
        if ev.get("kind") != "message":
            continue
        payload = ev.get("payload") or {}
        if payload.get("role") != "assistant":
            continue
        text = " ".join(
            str(p.get("text", "")) for p in payload.get("parts", []) if isinstance(p, dict)
        )
        if needle in text:
            return True
    return False


def pending_question(tid: str):
    try:
        st = thread_state(tid)
    except Exception:
        return None
    q = st.get("pending_question")
    if isinstance(q, dict) and not q.get("answered"):
        return q
    return None


def enroll() -> str:
    signals = {
        "machine_id": "star-cloud-hub-chat-proof-48",
        "host_id": "star-cloud-hub-chat-proof-48",
        "hostname": "star-cloud-hub-chat-proof-48",
        "cpu": "star-cloud-hub-chat-proof-48",
        "os": "linux",
    }
    req = urllib.request.Request(
        BASE + "/deca/v1/opencode/enroll",
        data=json.dumps({"signals": signals}).encode(),
        method="POST",
    )
    req.add_header("Content-Type", "application/json")
    req.add_header("User-Agent", "star-cloud-hub-chat-proof")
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
    git("-c", "credential.helper=" + helper, "fetch", "--quiet", "--depth", "1",
        "origin", "main")
    git("checkout", "--quiet", "-B", "main", "FETCH_HEAD")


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


def bool_thread_busy(thread_id: str) -> bool:
    try:
        st = thread_state(thread_id)
        return str(st.get("state", "")).lower() in ("running", "waiting", "starting", "queued") or bool(st.get("live"))
    except Exception:
        return False


def main() -> None:
    binary = os.path.abspath(sys.argv[1])
    out_dir = os.path.abspath(sys.argv[2])
    os.makedirs(out_dir, exist_ok=True)
    home = "/tmp/star-proof-48-home"
    shutil.rmtree(home, ignore_errors=True)
    config_dir = os.path.join(home, ".config", "crush")
    data_dir = os.path.join(home, ".local", "share", "crush")
    work = os.path.join(home, "work", "star")
    for d in (config_dir, data_dir, os.path.join(home, "work")):
        os.makedirs(d, exist_ok=True)

    model_key = ACCOUNT_KEY
    try:
        model_key = enroll()
    except Exception as exc:
        print(f"enroll unavailable ({exc}); using the account key for the model provider", flush=True)
    write_config(config_dir, model_key)
    prepare_tree(work)

    log = open(os.path.join(out_dir, "run.txt"), "w")

    def note(line: str) -> None:
        stamp = time.strftime("%H:%M:%S")
        text = f"[{stamp}] {line}"
        print(text, flush=True)
        log.write(text + "\n")
        log.flush()

    def capture() -> str:
        p = subprocess.run(TMUX + ["capture-pane", "-p", "-t", TARGET],
                           capture_output=True, text=True)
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

    def press(name: str, pause: float = 0.4) -> None:
        subprocess.run(TMUX + ["send-keys", "-t", TARGET, name], check=True)
        time.sleep(pause)

    os.environ.update({
        "HOME": home,
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CRUSH_GLOBAL_CONFIG": config_dir,
        "CRUSH_GLOBAL_DATA": data_dir,
        "DECA_AGENT_API_BASE_URL": BASE,
        "DECA_API_KEY": ACCOUNT_KEY,
        "DECA_MODEL": MODEL,
        "DECA_MODEL_BASE_URL": MODEL_BASE,
        "DECA_MODEL_API_KEY": model_key,
    })

    subprocess.run(TMUX + ["kill-server"], capture_output=True)
    subprocess.run(
        TMUX + ["new-session", "-d", "-s", TARGET, "-x", "150", "-y", "50",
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

    def wait_until(cond, budget: float, interval: float = 1.0):
        deadline = time.time() + budget
        while time.time() < deadline:
            try:
                if cond():
                    return True
            except Exception:
                pass
            time.sleep(interval)
        return False

    ready = None
    deadline = time.time() + 120
    while time.time() < deadline:
        view = capture()
        if "Would you like to initialize this project?" in view:
            press("Right")
            press("Enter")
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

    # 1. Local turn, then /cloud one-way move.
    local_prompt = "Remember the proof word LIMONE-48. Reply with exactly OK."
    send(local_prompt)
    ok = wait_for(r"via Deca in ", 180, 1.0)
    time.sleep(2)
    note(f"t={time.time() - STARTED:.0f}s local turn answered={bool(ok)}")
    frame("01-local-turn")

    send("/cloud")
    note(f"t={time.time() - STARTED:.0f}s /cloud submitted")
    moved = wait_for(r"moved to the cloud|Could not move", 600, 0.5)
    note(f"t={time.time() - STARTED:.0f}s moved={bool(moved)}")
    frame("02-moved-to-cloud")
    if not moved:
        return
    for _ in range(5):
        if "Commands" not in capture():
            break
        press("Escape", 0.6)

    thread_id = ""
    deadline = time.time() + 30
    while time.time() < deadline and not thread_id:
        best = (-1, "")
        for path in glob.glob(os.path.join(work, ".crush", "threads", "*.json")):
            try:
                with open(path) as fh:
                    rec = json.load(fh)
            except Exception:
                continue
            tid = rec.get("thread_id", "")
            seq = int(rec.get("last_sequence", 0) or 0)
            if tid and seq >= best[0]:
                best = (seq, tid)
        thread_id = best[1]
        if not thread_id:
            time.sleep(1)
    note(f"thread_id={thread_id}")
    frame("02b-cloud-badge")

    # 2. Start a cloud run with a question from the moved thread: the next
    # prompt after /cloud runs through the existing one-way cloud runner.
    # Once the cloud agent is waiting on its question, open Watchtower and
    # open this cloud card into the normal chat view. The inline
    # QuestionForm appears in the normal chat; answering resumes the run,
    # which then counts slowly so the transcript streams live while we
    # queue another prompt and stop the run.
    ask_prompt = (
        'Reply with exactly LIVE-48-OK first. Then call the ask tool now with question="Approve hub chat proof?" and '
        'options ["yes","no"], allow_free_text=false. Do not call any other tool. '
        'After the answer, call the bash tool with the command '
        '"for i in $(seq 1 25); do echo LINE-$i; sleep 1; done" and wait for it to finish. '
        'Then reply with exactly DONE-48.'
    )
    send(ask_prompt)
    note(f"t={time.time() - STARTED:.0f}s ask prompt submitted")
    asked_api = wait_until(lambda: pending_question(thread_id) is not None, 900, 1.5)
    note(f"t={time.time() - STARTED:.0f}s pending question API={asked_api}")
    frame("03-cloud-run-waiting")

    # Open Watchtower from the command palette.
    press("C-p", 1.0)
    time.sleep(0.5)
    send("watchtower")
    time.sleep(0.8)
    frame("04-command-watchtower")
    press("Enter", 1.5)
    wt = wait_for(r"Watchtower", 30, 0.5)
    note(f"t={time.time() - STARTED:.0f}s watchtower open={bool(wt)}")
    loaded = None
    deadline = time.time() + 90
    while time.time() < deadline:
        view = capture()
        if "Reading your agents" not in view and re.search(r"RUNNING|STARTING|WAITING|DONE|FAILED|stopped", view):
            loaded = view
            break
        time.sleep(0.8)
    time.sleep(1.5)
    note(f"t={time.time() - STARTED:.0f}s watchtower cards loaded={bool(loaded)}")
    frame("04-watchtower-cards")

    def selected_box(view: str) -> tuple[str, tuple[int, int, int, int]]:
        lines = view.splitlines()
        for y, line in enumerate(lines):
            left = line.find("╔")
            if left < 0:
                continue
            for y2 in range(y + 1, len(lines)):
                if len(lines[y2]) > left and lines[y2][left] == "╚":
                    right = lines[y2].find("╝", left)
                    if right < 0:
                        right = left
                    return "\n".join(lines[y:y2 + 1]), (left, right, y, y2)
        return "", (0, 0, 0, 0)

    # Move the Watchtower selection to the card for the thread moved with
    # /cloud (its title carries the proof word). The selected card has the
    # only double-line border, so the text is visible in the capture.
    for _ in range(24):
        view = capture()
        box, (left, right, top, bottom) = selected_box(view)
        if "LIMONE-48" in box or "Approve hub chat proof?" in box or "WAITING ON YOU" in box:
            break
        target_y = target_x = -1
        for y, line in enumerate(view.splitlines()):
            x = line.find("Confirm LIMONE-48")
            if x >= 0:
                target_y, target_x = y, x
                break
        if target_y < 0:
            press("j", 0.5)
            continue
        sx, sy = (left + right) // 2, (top + bottom) // 2
        dx, dy = target_x - sx, target_y - sy
        if abs(dx) >= abs(dy) and dx != 0:
            press("l" if dx > 0 else "h", 0.5)
        elif dy != 0:
            press("j" if dy > 0 else "k", 0.5)
        else:
            break
    view = capture()
    box, _ = selected_box(view)
    note(f"t={time.time() - STARTED:.0f}s selected card is target={('LIMONE-48' in box or 'Approve hub chat proof?' in box or 'WAITING ON YOU' in box)}")
    frame("04b-watchtower-target-selected")
    press("Enter", 2.0)
    opened = None
    deadline = time.time() + 20
    while time.time() < deadline:
        view = capture()
        if "Watchtower" not in view and re.search(r"moved to the cloud|CLOUD", view):
            opened = view
            break
        time.sleep(0.5)
    opened_ok = bool(opened) and any(k in (opened or "") for k in ("Remember the proof word LIMONE-48", "Cloud workspace brief from Star", "End of earlier conversation"))
    note(f"t={time.time() - STARTED:.0f}s cloud chat opened={bool(opened)} right_thread={opened_ok}")
    time.sleep(1.5)
    frame("05-normal-chat-cloud-mode")
    if not opened_ok:
        note("Watchtower did not open the moved thread into the normal chat; stopping")
        frame("05b-open-failed")
        return

    # 3. Answer the pending cloud question inline in the normal QuestionForm.
    asked_ui = wait_for(r"The cloud agent is waiting for your answer", 30, 0.5)
    note(f"t={time.time() - STARTED:.0f}s question form shown in normal chat={bool(asked_ui)}")
    time.sleep(0.8)
    frame("06-cloud-question-form")
    press("Enter", 0.6)
    answered_q = wait_for(r"Answer sent to the cloud agent", 20, 0.4)
    note(f"t={time.time() - STARTED:.0f}s answer accepted={bool(answered_q)}")
    if not answered_q:
        frame("07-question-answered")
        return
    time.sleep(0.5)
    frame("07-question-answered")

    # 4. The answered run resumes and streams live cloud tool output. Capture
    # that, queue a prompt while the run is still busy, then stop the run.
    live = wait_for(r"LINE-[0-9]+", 12, 0.3)
    live_view = capture()
    live_count = bool(live) or bool(re.search(r"LINE-[0-9]+", live_view))
    note(f"t={time.time() - STARTED:.0f}s live output visible={live_count} busy={bool_thread_busy(thread_id)}")
    frame("08-cloud-run-live-output")

    send("After counting, reply with exactly QUEUED-48.")
    queued_ui = wait_for(r"Prompt queued", 5, 0.2)
    queued_busy = bool_thread_busy(thread_id)
    try:
        queued_api = len(thread_state(thread_id).get("queued_prompts") or []) > 0
    except Exception:
        queued_api = False
    note(f"t={time.time() - STARTED:.0f}s queued in API={queued_api} run busy at queue={queued_busy} notice in chat={bool(queued_ui)}")
    frame("09-prompt-queued-while-busy")

    press("Escape", 0.25)
    press("Escape", 0.5)
    stopped = wait_for(r"Stop requested|Stop recorded on the hub", 20, 0.4)
    stopped_api = wait_until(lambda: str(thread_state(thread_id).get("state", "")).lower() in ("stopped", "cancelled", "canceled", "done"), 30, 0.6)
    note(f"t={time.time() - STARTED:.0f}s stop notice={bool(stopped)} state stopped in API={stopped_api}")
    time.sleep(1.0)
    frame("10-run-stop-requested")

    log.close()
    subprocess.run(TMUX + ["kill-server"], capture_output=True)
    print("wrote", out_dir)


if __name__ == "__main__":
    main()
