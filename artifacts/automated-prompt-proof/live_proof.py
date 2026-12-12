"""Prove automated prompts stay marked in a real Star run (issue #53).

One real Star TUI session, one real scheduler:

  1. The database is created by the real binary.
  2. The real TUI starts and the session is created by the first prompt. A prompt typed into the composer is
     answered by a scripted OpenAI-compatible model (this machine has no
     provider credentials; the stub is the only fake here). During that
     turn the model calls the real `schedule_wakeup` tool, which stores a
     durable wakeup with a prompt no person typed.
  3. The stored schedule fires on its own, Star runs the wakeup prompt, and
     the model answers it (cancelling the schedule with the same tool).
  5. Frames are cut from the screen the real binary painted, and the saved
     transcript is read back with `star-core session show` (human and JSON).

Usage:
    python3 live_proof.py <star-core-binary> <out-dir>
"""

from __future__ import annotations

import fcntl
import json
import re
import os
import pty
import select
import shutil
import socket
import signal
import sqlite3
import struct
import subprocess
import sys
import tempfile
import termios
import time

import pyte

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.dirname(HERE))
sys.path.insert(0, HERE)
from make_proof import render_png  # noqa: E402

COLS, ROWS = 170, 45
ANSI = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]")


def plain(text: str) -> str:
    """Drop SGR sequences so a check reads the text a person reads."""
    return ANSI.sub("", text)
PORT = int(os.environ.get("PORT", "8987"))
TYPED = "Ship the fix for the flaky release job."
WAKEUP = "Nightly check: report the build status of the release workflow."
TYPED_REPLY = "Pushed the fix"
WAKEUP_REPLY = "finished green"


class Screen(pyte.Screen):
    """pyte 0.8 rejects private (CSI ? ... m) SGR, which Star sends."""

    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs)


def write_config(home: str) -> None:
    config_dir = os.path.join(home, ".config", "crush")
    os.makedirs(config_dir, exist_ok=True)
    cfg = {
        "options": {
            "disable_default_providers": True,
            "disable_provider_auto_update": True,
            "disable_notifications": True,
        },
        "providers": {
            "local": {
                "id": "local",
                "name": "Local",
                "type": "openai-compat",
                "base_url": f"http://127.0.0.1:{PORT}/v1",
                "api_key": "test",
                "models": [
                    {
                        "id": "proof-model",
                        "name": "Proof Model",
                        "context_window": 200000,
                        "default_max_tokens": 4096,
                    }
                ],
            }
        },
        "models": {
            "large": {"provider": "local", "model": "proof-model"},
            "small": {"provider": "local", "model": "proof-model"},
        },
    }
    path = os.path.join(config_dir, "crush.json")
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as fh:
        json.dump(cfg, fh)


def env_for(home: str) -> dict:
    return {
        **os.environ,
        "HOME": home,
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CLICOLOR_FORCE": "1",
        "CRUSH_GLOBAL_CONFIG": os.path.join(home, ".config", "crush"),
        "CRUSH_GLOBAL_DATA": os.path.join(home, ".local", "share", "crush"),
    }


def workspace_db(work: str) -> str:
    return os.path.join(work, ".crush", "crush.db")


def open_pty(core: str, home: str, work: str, args: list[str]):
    master, slave = pty.openpty()
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 1700, 1000))
    proc = subprocess.Popen(
        [core, *args],
        stdin=slave,
        stdout=slave,
        stderr=slave,
        cwd=work,
        env=env_for(home),
        preexec_fn=os.setsid,
    )
    os.close(slave)
    return proc, master


class Recorder:
    def __init__(self, proc, master):
        self.proc = proc
        self.master = master
        self.screen = Screen(COLS, ROWS)
        self.stream = pyte.ByteStream(self.screen)
        self.raw = bytearray()

    def pump(self, seconds: float) -> bool:
        end = time.time() + seconds
        while time.time() < end:
            ready, _, _ = select.select([self.master], [], [], 0.05)
            if not ready:
                continue
            try:
                data = os.read(self.master, 65536)
            except OSError:
                return False
            if not data:
                return False
            self.raw += data
            self.stream.feed(data)
        return True

    def send(self, text: str) -> None:
        os.write(self.master, text.encode())

    def type_text(self, text: str) -> None:
        for ch in text:
            self.send(ch)
            self.pump(0.01)

    def text(self) -> str:
        return "\n".join(self.screen.display)

    def wait_for(self, needles, timeout: float, absent=False, mode="any"):
        if isinstance(needles, str):
            needles = [needles]
        deadline = time.time() + timeout
        while time.time() < deadline:
            self.pump(0.2)
            current = self.text()
            found = [n in current for n in needles]
            hit = all(found) if mode == "all" else any(found)
            if hit != absent:
                return current
        raise TimeoutError(f"timed out waiting for {needles!r} (absent={absent})")

    def settle(self, seconds: float = 2.0) -> None:
        last = ""
        stable = 0
        deadline = time.time() + seconds + 20
        while time.time() < deadline:
            self.pump(0.3)
            current = self.text()
            if current == last:
                stable += 1
                if stable >= 3 and time.time() > deadline - seconds - 15:
                    return
            else:
                stable = 0
            last = current

    def snapshot(self):
        # Copy each row and fill unwritten cells: the live buffer keeps
        # changing, and a still taken earlier must not pick up later writes.
        rows = []
        for y in range(ROWS):
            row = dict(self.screen.buffer[y])
            for x in range(COLS):
                row.setdefault(x, self.screen.default_char)
            rows.append(row)
        return rows


def boot_database(core: str, home: str, work: str) -> None:
    """Create the store with the real binary, then quit it cleanly.

    A killed first run can leave a write lock behind and stall the next
    launch, so the boot run waits for the editor and leaves with ctrl+c.
    """
    db = workspace_db(work)
    if os.path.exists(db):
        return
    # A first launch on a cold data directory is occasionally slow to paint;
    # retry the boot run rather than fail the whole proof on it.
    for attempt in range(3):
        proc, master = open_pty(core, home, work, [])
        rec = Recorder(proc, master)
        landed = False
        try:
            rec.wait_for(["Proof Model via Local", "Would you like to initialize"], 150)
            landed = True
        except TimeoutError:
            with open(f"/tmp/bootfail-{attempt}.txt", "w") as fh:
                fh.write(rec.text())
        finally:
            rec.send("\x03")
            rec.pump(3)
            kill(proc)
            os.close(master)
        if landed and os.path.exists(db):
            time.sleep(1)
            return
        time.sleep(2)
    raise RuntimeError("the real binary never created its database")


def kill(proc) -> None:
    try:
        os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
    except (ProcessLookupError, PermissionError):
        pass
    try:
        proc.wait(timeout=10)
    except subprocess.TimeoutExpired:
        pass


def seed_session(db: str, session_id: str) -> None:
    conn = sqlite3.connect(db)
    try:
        now = int(time.time())
        conn.execute(
            "insert into sessions (id, title, updated_at, created_at) values (?, ?, ?, ?)",
            (session_id, "Release check", now, now),
        )
        conn.commit()
    finally:
        conn.close()


def show_transcript(core: str, home: str, work: str, session_id: str) -> tuple[dict, str]:
    env = env_for(home)
    js = subprocess.run(
        [core, "session", "show", session_id, "--json"],
        cwd=work,
        env=env,
        capture_output=True,
        text=True,
        timeout=120,
    )
    if js.returncode != 0:
        raise RuntimeError(f"session show --json failed: {js.stderr}")
    human = subprocess.run(
        [core, "session", "show", session_id],
        cwd=work,
        env=env,
        capture_output=True,
        text=True,
        timeout=120,
    )
    if human.returncode != 0:
        raise RuntimeError(f"session show failed: {human.stderr}")
    return json.loads(js.stdout), human.stdout


def user_prompts(session_json: dict) -> list[tuple[str, bool]]:
    out = []
    for message in session_json["messages"]:
        if message["role"] != "user":
            continue
        for part in message["parts"]:
            if part.get("type") == "text":
                out.append((part.get("text", ""), bool(part.get("automated"))))
    return out


def latest_session(db: str) -> str:
    conn = sqlite3.connect(db)
    try:
        row = conn.execute(
            "select id from sessions order by updated_at desc limit 1"
        ).fetchone()
    finally:
        conn.close()
    if not row:
        raise RuntimeError("the run created no session")
    return row[0]


def run_live(core, home, work, out_dir):
    stub_log = os.path.join(out_dir, "stub-requests.jsonl")
    stub = subprocess.Popen(
        [sys.executable, os.path.join(HERE, "stub_model.py"), str(PORT), stub_log]
    )
    try:
        time.sleep(1)
        if stub.poll() is not None:
            raise RuntimeError(f"the stub model exited on port {PORT}")
        proc, master = open_pty(core, home, work, [])
        rec = Recorder(proc, master)
        frames = {}
        try:
            print("waiting for the TUI to land", flush=True)
            landing = rec.wait_for(["Proof Model via Local", "Would you like to initialize"], 420)
            print("landed", flush=True)
            if "Would you like to initialize" in landing:
                rec.send("\x1b")
                rec.wait_for("Proof Model via Local", 60)
            # Let startup finish before typing: keys sent mid-startup are
            # dropped and the composer stays empty.
            rec.pump(3)
            rec.settle(2)

            for attempt in range(3):
                rec.type_text(TYPED)
                try:
                    rec.wait_for(TYPED, 5)
                    break
                except TimeoutError:
                    if attempt == 2:
                        raise
            time.sleep(0.4)
            rec.send("\r")
            print("typed prompt submitted", flush=True)
            rec.wait_for(TYPED_REPLY, 180)
            print("typed prompt answered", flush=True)
            rec.settle(2)
            frames["typed"] = rec.snapshot()
            typed_screen = rec.text()

            # The stored schedule fires by itself; nothing is typed now.
            print("waiting for the scheduled wakeup", flush=True)
            rec.wait_for([WAKEUP, "Automated"], 180, mode="all")
            print("wakeup prompt on screen", flush=True)
            rec.wait_for(WAKEUP_REPLY, 150)
            rec.settle(3)
            frames["both"] = rec.snapshot()
            both_screen = rec.text()
        except Exception:
            with open("/tmp/livefail.txt", "w") as fh:
                fh.write(rec.text())
            raise
        finally:
            kill(proc)
            os.close(master)
    finally:
        stub.terminate()
        try:
            stub.wait(timeout=10)
        except subprocess.TimeoutExpired:
            stub.kill()

    render_png(
        frames["typed"],
        COLS,
        ROWS,
        "Real Star run: a prompt typed into the composer, before any wakeup fires",
        os.path.join(out_dir, "01-typed-prompt-1700x1000.png"),
    )
    render_png(
        frames["both"],
        COLS,
        ROWS,
        "Same real Star thread: the typed prompt, then a scheduled wakeup Star "
        "sent itself (muted, badged Automated)",
        os.path.join(out_dir, "02-automated-prompt-1700x1000.png"),
    )

    session_id = latest_session(workspace_db(work))
    session_json, human = show_transcript(core, home, work, session_id)
    with open(os.path.join(out_dir, "saved-transcript.json"), "w") as fh:
        json.dump(session_json, fh, indent=2)
    with open(os.path.join(out_dir, "saved-transcript.txt"), "w") as fh:
        fh.write(human)
    with open(os.path.join(out_dir, "saved-transcript-plain.txt"), "w") as fh:
        fh.write(plain(human))
    with open(os.path.join(out_dir, "screen-typed.txt"), "w") as fh:
        fh.write(typed_screen)
    with open(os.path.join(out_dir, "screen-both.txt"), "w") as fh:
        fh.write(both_screen)

    prompts = user_prompts(session_json)
    checks = [
        ("typed prompt was answered in the TUI", TYPED_REPLY in typed_screen),
        ("typed frame has no Automated badge", "Automated" not in typed_screen),
        ("both prompts are in one thread", TYPED in both_screen and WAKEUP in both_screen),
        ("the automated frame has exactly one badge", both_screen.count("Automated") == 1),
        ("the wakeup answered in the TUI", WAKEUP_REPLY in both_screen),
        ("saved transcript has two prompts", len(prompts) == 2),
        (
            "saved transcript marks the typed prompt as typed",
            len(prompts) == 2 and prompts[0][0] == TYPED and not prompts[0][1],
        ),
        (
            "saved transcript records the automated prompt",
            len(prompts) == 2 and prompts[1][0] == WAKEUP and prompts[1][1],
        ),
        (
            "human saved transcript shows the badge once",
            plain(human).count("Automated") == 1,
        ),
        (
            "human saved transcript keeps both prompts",
            WAKEUP in plain(human) and TYPED in plain(human),
        ),
    ]
    report = "\n".join(f"[{'PASS' if ok else 'FAIL'}] {name}" for name, ok in checks)
    with open(os.path.join(out_dir, "checks.txt"), "w") as fh:
        fh.write(report + "\n")
    print(report)
    print("\nSaved transcript prompts: " + json.dumps(prompts, indent=2))
    print("\nsession: " + session_id)
    return all(ok for _, ok in checks)


def main() -> int:
    global PORT
    core = os.path.abspath(sys.argv[1])
    out_dir = os.path.abspath(sys.argv[2])
    os.makedirs(out_dir, exist_ok=True)
    # Take a free port: a leftover stub from an interrupted run must not make
    # this proof talk to the wrong model.
    probe = socket.socket()
    probe.bind(("127.0.0.1", 0))
    PORT = probe.getsockname()[1]
    probe.close()
    scratch = os.path.join(tempfile.gettempdir(), f"automated-prompt-live-{os.getpid()}")
    shutil.rmtree(scratch, ignore_errors=True)
    home = os.path.join(scratch, "home")
    work = os.path.join(home, "work")
    for sub in ("", ".config/crush", ".local/share/crush", "work"):
        os.makedirs(os.path.join(home, sub), exist_ok=True)
    write_config(home)
    subprocess.run(["git", "init", "-q"], cwd=work, check=True)

    boot_database(core, home, work)

    ok = run_live(core, home, work, out_dir)
    print("db: " + workspace_db(work))
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
