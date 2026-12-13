#!/usr/bin/env python3
"""Capture the Credits readout from the real Star TUI.

The binary is the real Star built from this worktree. Three stages:

  live         the real Deca account API and the real Deca model. The
               balance, the cost of the run in progress and the cost of the
               last run all come from the account's ledger.
  signed-out   a scripted local model and no Star credential, so the run
               still works and the readout says the balance is unknown.
  server-down  a scripted local model and an account API that cannot be
               reached, so the readout says the balance is unknown and the
               run keeps going.

No frame contains a credential: the config references $DECA_API_KEY, and
the TUI never prints an environment value or a session id.

Usage: capture.py <star-binary> <output-dir>
"""

import fcntl
import json
import os
import signal
import struct
import subprocess
import sys
import termios
import time
import select
from pathlib import Path

import pyte

COLS, ROWS = 150, 44
READY = ("Ready!", "Ready...", "Ready?", "Ready for instructions")
WORKING = ("Working!", "Working...", "Brrrrr...", "Prrrrrrrr...", "Processing...", "Thinking...")

HERE = Path(__file__).resolve().parent
STUB = HERE / "stub_model.py"


class Screen(pyte.Screen):
    """Drop private SGR (xterm modifyOtherKeys) that pyte rejects."""

    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs, **kwargs)


class Recorder:
    def __init__(self, argv, env, cwd, out):
        self.out = Path(out)
        self.screen = Screen(COLS, ROWS)
        self.stream = pyte.ByteStream(self.screen)
        self.pid, self.fd = os.forkpty()
        if self.pid == 0:
            os.chdir(cwd)
            os.execvpe(argv[0], argv, env)
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 1500, 900))

    def pump(self, timeout=0.05):
        ready, _, _ = select.select([self.fd], [], [], timeout)
        if not ready:
            return True
        try:
            data = os.read(self.fd, 1 << 16)
        except OSError:
            return False
        if not data:
            return False
        self.stream.feed(data)
        return True

    def send(self, text):
        os.write(self.fd, text.encode())

    def type_text(self, text, delay=0.004):
        for ch in text:
            self.send(ch)
            self.pump(0.002)
            time.sleep(delay)

    def text(self):
        return "\n".join(self.screen.display)

    def wait_for(self, needles, timeout=120, absent=False):
        if isinstance(needles, str):
            needles = (needles,)
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.pump(0.05):
                break
            text = self.text()
            for needle in needles:
                if (needle in text) != absent:
                    return needle
        raise TimeoutError(f"timed out waiting for {needles!r}")

    def stable(self, seconds=0.8, timeout=30):
        deadline = time.time() + timeout
        last = self.text()
        since = time.time()
        while time.time() < deadline:
            self.pump(0.05)
            current = self.text()
            if current != last:
                last, since = current, time.time()
            elif time.time() - since >= seconds:
                return
        raise TimeoutError("screen never settled")

    def save(self, name):
        path = self.out / name
        path.write_text(self.text() + "\n")
        print(f"  frame {name}", flush=True)

    def close(self):
        try:
            os.kill(self.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        try:
            os.waitpid(self.pid, 0)
        except ChildProcessError:
            pass


def landing(rec):
    """Get past the first-run initialization question to the editor."""
    hit = rec.wait_for(("Would you like to initialize", "YOLO MODE", "Ready"), timeout=150)
    if hit == "Would you like to initialize":
        rec.send("\x1b")
        time.sleep(1.2)
    rec.stable(1.0)


def settled(rec, quiet=3.0, timeout=180):
    """Wait until the screen stops changing: a running turn keeps it moving."""
    deadline = time.time() + timeout
    last = rec.text()
    since = time.time()
    while time.time() < deadline:
        if not rec.pump(0.05):
            return
        current = rec.text()
        if current != last:
            last, since = current, time.time()
        elif time.time() - since >= quiet:
            return
    raise TimeoutError("the run never settled")


def make_run(root, stage, provider, model, env_extra):
    run = Path(root) / f"run-{stage}"
    home = run / "home"
    workspace = run / "workspace"
    home.mkdir(parents=True)
    workspace.mkdir(parents=True)
    (workspace / "crush.json").write_text(json.dumps({
        "options": {
            "disable_default_providers": True,
            "disable_provider_auto_update": True,
            "disable_notifications": True,
        },
        "providers": {"model": provider},
        "models": {
            "large": {"provider": "model", "model": model},
            "small": {"provider": "model", "model": model},
        },
    }, indent=2))
    subprocess.run(["git", "init", "-q"], cwd=workspace, check=True)
    subprocess.run(
        ["git", "-c", "user.name=Proof", "-c", "user.email=proof@example.invalid",
         "commit", "-q", "--allow-empty", "-m", "fixture"],
        cwd=workspace, check=True,
    )
    env = {
        "HOME": str(home),
        "PATH": os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin"),
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "CLICOLOR_FORCE": "1",
        "XDG_CONFIG_HOME": str(home / ".config"),
        "XDG_DATA_HOME": str(home / ".local" / "share"),
        "CRUSH_GLOBAL_CONFIG": str(home / ".config" / "crush"),
        "CRUSH_GLOBAL_DATA": str(home / ".local" / "share" / "crush"),
    }
    env.update(env_extra)
    return workspace, env


def run_prompt(rec, prompt):
    rec.type_text(prompt)
    time.sleep(0.4)
    rec.send("\r")


def drive_low(star, root, out, session_id):
    """A live balance read for an account with 0 credits: the one warning."""
    provider = {
        "id": "stub",
        "name": "Stub",
        "type": "openai-compat",
        "base_url": "http://127.0.0.1:8793/v1",
        "api_key": "stub",
        "models": [{
            "id": "stub-model",
            "name": "Stub",
            "context_window": 200000,
            "default_max_tokens": 512,
        }],
    }
    workspace, env = make_run(root, "low", provider, "stub-model",
                              {"DECA_SESSION_ID": session_id})
    rec = Recorder([star], env, str(workspace), out)
    try:
        landing(rec)
        # The notice is one line in the conversation; still the screen while
        # it is on it, before a run pushes it up out of sight.
        deadline = time.time() + 20
        while time.time() < deadline:
            rec.pump(0.05)
            if "Low credits" in rec.text():
                break
        rec.stable(0.6)
        rec.save("02-live-low-balance.txt")
    finally:
        rec.close()


def drive_live(star, root, out):
    provider = {
        "id": "deca",
        "name": "Deca",
        "type": "openai-compat",
        "base_url": "https://api.genlabs.dev/deca/v1",
        "api_key": "$DECA_API_KEY",
        "models": [{
            "id": "deca-2.6-mini",
            "name": "Deca 2.6 Mini",
            "context_window": 1000000,
            "default_max_tokens": 256,
        }],
    }
    workspace, env = make_run(root, "live", provider, "deca-2.6-mini",
                              {"DECA_API_KEY": os.environ["DECA_API_KEY"]})
    rec = Recorder([star], env, str(workspace), out)
    try:
        landing(rec)
        # Two steps: a tool call, then the reply. The gateway charges each
        # finished step, so the run's cost so far becomes visible mid-run.
        run_prompt(rec, "Run `echo hi` with bash, then reply with exactly: WALRUS")
        # Catch the run in progress: the ledger moves when a step is charged.
        deadline = time.time() + 120
        midrun = False
        last = rec.text()
        since = time.time()
        while time.time() < deadline:
            rec.pump(0.05)
            text = rec.text()
            if text != last:
                last, since = text, time.time()
            if not midrun and "this run" in text:
                rec.save("00-live-run-in-progress.txt")
                midrun = True
            if time.time() - since >= 3.0:
                break
        if not midrun:
            print("  (run finished before a mid-run frame was caught)", flush=True)
        # The gateway charges in the background: give the closing read and
        # its one follow-up read time to land before the still.
        time.sleep(7)
        rec.stable(1.0)
        rec.save("01-live-balance.txt")
    finally:
        rec.close()


def drive_stub(star, root, out, stage, env_extra, port, log):
    provider = {
        "id": "stub",
        "name": "Stub",
        "type": "openai-compat",
        "base_url": f"http://127.0.0.1:{port}/v1",
        "api_key": "stub",
        "models": [{
            "id": "stub-model",
            "name": "Stub",
            "context_window": 200000,
            "default_max_tokens": 512,
        }],
    }
    workspace, env = make_run(root, stage, provider, "stub-model", env_extra)
    rec = Recorder([star], env, str(workspace), out)
    try:
        landing(rec)
        run_prompt(rec, "Reply with exactly: ok")
        if stage == "server-down":
            # The model call fails too; the frame we want is the balance line
            # next to the error the run already reports for itself.
            time.sleep(12)
        else:
            settled(rec)
        rec.stable(1.6)
        rec.save(name_for(stage))
    finally:
        rec.close()


def name_for(stage):
    if stage == "signed-out":
        return "03-signed-out-run-continues.txt"
    return "04-server-down-run-continues.txt"


def start_stub(port, log):
    proc = subprocess.Popen(
        [sys.executable, str(STUB), str(port), str(log)],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    time.sleep(0.8)
    return proc


def main():
    star, out = sys.argv[1:3]
    # The child chdirs into its workspace, so the binary is named by its
    # absolute path.
    star = os.path.abspath(star)
    root = Path(out)
    root.mkdir(parents=True, exist_ok=True)
    for old in root.glob("0*.txt"):
        old.unlink()

    print("stage live", flush=True)
    drive_live(star, root, out)

    if os.environ.get("STAR_PROOF_SESSION_ID"):
        print("stage low-balance", flush=True)
        stub = start_stub(8793, root / "stub-low.jsonl")
        try:
            drive_low(star, root, out, os.environ["STAR_PROOF_SESSION_ID"])
        finally:
            stub.terminate()

    print("stage signed-out", flush=True)
    stub = start_stub(8791, root / "stub-signed-out.jsonl")
    try:
        env = {k: v for k, v in os.environ.items() if k not in ("DECA_API_KEY", "DECA_SESSION_ID")}
        drive_stub(star, root, out, "signed-out",
                   {"PATH": env.get("PATH", "/usr/bin:/bin")}, 8791,
                   root / "stub-signed-out.jsonl")
    finally:
        stub.terminate()

    print("stage server-down", flush=True)
    stub = start_stub(8792, root / "stub-server-down.jsonl")
    try:
        drive_stub(star, root, out, "server-down",
                   {"DECA_API_KEY": os.environ["DECA_API_KEY"],
                    "DECA_AGENT_API_BASE_URL": "http://127.0.0.1:1"}, 8792,
                   root / "stub-server-down.jsonl")
    finally:
        stub.terminate()

    print("done", flush=True)


if __name__ == "__main__":
    main()
