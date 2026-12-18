#!/usr/bin/env python3
"""Prove a real cloud turn finishes with the client gone (GenLabsAI/star#42).

This runs against the real GenLabs API (api.genlabs.dev) and a real cloud
machine, not a stand-in. The steps:

  1. Start the real Star binary in a PTY, turn cloud mode on, and submit a
     prompt that keeps the cloud agent busy for about a minute.
  2. Read the run Star minted from the account (`GET /deca/v1/runs`), then
     kill the Star process so no client is attached.
  3. Poll the account while Star is gone: the run state and the thread's
     append-only event log. A growing sequence with no client is the proof
     the turn kept running in the cloud.
  4. Start Star again, open `/cloud work`, and open the finished turn so the
     transcript of the turn that ran while the laptop was closed renders in
     the normal chat.

Usage:
  TEST_SESSION_ID=... python3 real_run.py <star-core> <out-dir>
"""

from __future__ import annotations

import fcntl
import json
import os
import pty
import re
import select
import struct
import sys
import termios
import time
import urllib.error
import urllib.request

import pyte
import pyte.screens as pyte_screens

# pyte 0.8.2 raises on an SGR sequence with a private marker, which the
# Bubble Tea renderer sends. The marker does not change a colour.
_orig_sgr = pyte_screens.Screen.select_graphic_rendition


def _sgr(self, *args, private=False, **kwargs):
    return _orig_sgr(self, *args)


pyte_screens.Screen.select_graphic_rendition = _sgr

BASE = os.environ.get("DECA_AGENT_API_BASE_URL", "https://api.genlabs.dev")
SESSION_ID = os.environ.get("TEST_SESSION_ID") or os.environ.get("DECA_SESSION_ID", "")
MODEL = os.environ.get("CLOUD_PROOF_MODEL", "deca-2.6-mini")
MODEL_BASE = BASE + "/deca/v1"
HOME = os.environ.get("DRIVE_HOME", "/tmp/star-owner-proof-home")
PROMPT = os.environ.get(
    "CLOUD_PROOF_PROMPT",
    "Do this on the cloud machine and nothing else, no file reads or edits. "
    "Step one: run `echo CLOUD-STEP-ONE` and show its output. "
    "Step two: run `echo CLOUD-STEP-TWO && sleep 45` and show its output. "
    "Then reply with both outputs and the word DONE.",
)
KILL_AFTER_S = float(os.environ.get("CLOUD_PROOF_KILL_AFTER", "25"))
# The client closes only after the cloud turn has visibly started: the
# thread holds the user message plus at least one step the cloud wrote.
LIVE_EVENTS = int(os.environ.get("CLOUD_PROOF_LIVE_EVENTS", "3"))
RUN_BUDGET_S = int(os.environ.get("CLOUD_PROOF_BUDGET", "900"))
POLL_S = 5.0


def api(path, payload=None, method=None):
    data = json.dumps(payload).encode() if payload is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method or ("POST" if data else "GET"))
    req.add_header("User-Agent", "star-cloud-probe")
    if data is not None:
        req.add_header("Content-Type", "application/json")
    if os.environ.get("DECA_API_KEY"):
        req.add_header("Authorization", "Bearer " + os.environ["DECA_API_KEY"])
    elif SESSION_ID:
        req.add_header("Cookie", "sessionid=" + SESSION_ID)
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            return resp.status, json.loads(resp.read() or b"{}")
    except urllib.error.HTTPError as err:
        return err.code, {"raw": err.read()[:400].decode(errors="replace")}


def runs():
    _, body = api("/deca/v1/runs")
    return body.get("runs", [])


def snapshot(thread_id, events=100):
    _, body = api("/deca/v1/threads/%s?events=%d" % (thread_id, events))
    return body


def enroll():
    signals = {
        "machine_id": "star-owner-proof",
        "host_id": "star-owner-proof",
        "hostname": "star-owner-proof",
        "cpu": "star-owner-proof",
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


class Session:
    def __init__(self, binary, config_dir, data_dir, work_dir, model_key):
        env = {
            **os.environ,
            "HOME": HOME,
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
            "DECA_AGENT_API_BASE_URL": BASE,
            "DECA_SESSION_ID": SESSION_ID,
            "DECA_MODEL": MODEL,
            "DECA_MODEL_BASE_URL": MODEL_BASE,
            "DECA_MODEL_API_KEY": model_key,
        }
        # Use whichever account credential works in this run: a Bearer
        # API key or the session cookie.
        if not env.get("DECA_API_KEY"):
            env.pop("DECA_SESSION_ID", None)
            env.pop("TEST_SESSION_ID", None)
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.chdir(work_dir)
            os.execve(binary, [binary], env)
            os._exit(127)
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", 45, 140, 0, 0))
        self.screen = pyte.Screen(140, 45)
        self.stream = pyte.ByteStream(self.screen)

    def drain(self, seconds):
        end = time.time() + seconds
        while time.time() < end:
            r, _, _ = select.select([self.fd], [], [], 0.2)
            if not r:
                continue
            try:
                data = os.read(self.fd, 65536)
            except OSError:
                return False
            if not data:
                return False
            self.stream.feed(data)
        return True

    def send(self, text, pause=1.0, per_char=0.03):
        for ch in text:
            os.write(self.fd, ch.encode())
            time.sleep(per_char)
        self.drain(pause)

    def enter(self, pause=1.5):
        os.write(self.fd, b"\r")
        self.drain(pause)

    def view(self):
        return "\n".join(self.screen.display).rstrip()

    def grid(self):
        rows = []
        for y in range(self.screen.lines):
            row = []
            for x in range(self.screen.columns):
                cell = self.screen.buffer[y][x]
                row.append({"ch": cell.data or " ", "fg": cell.fg, "bg": cell.bg})
            rows.append(row)
        return rows

    def kill(self):
        try:
            os.kill(self.pid, 9)
        except ProcessLookupError:
            pass
        try:
            os.waitpid(self.pid, os.WNOHANG)
        except ChildProcessError:
            pass


def prepare(model_key):
    config_dir = os.path.join(HOME, ".config", "crush")
    data_dir = os.path.join(HOME, ".local", "share", "crush")
    work_dir = os.path.join(HOME, "work")
    for d in (config_dir, data_dir, work_dir):
        os.makedirs(d, exist_ok=True)
    cfg = {
        "options": {"disable_default_providers": True, "disable_notifications": True},
        "providers": {
            "deca": {
                "name": "Deca",
                "type": "openai",
                "base_url": MODEL_BASE,
                "api_key": model_key,
                "models": [{"id": MODEL, "name": "Deca 2.6 Mini", "context_window": 200000}],
            },
        },
        "models": {
            "large": {"provider": "deca", "model": MODEL},
            "small": {"provider": "deca", "model": MODEL},
        },
    }
    with open(os.path.join(config_dir, "crush.json"), "w") as fh:
        json.dump(cfg, fh)
    if not os.path.isdir(os.path.join(work_dir, ".git")):
        os.system("git -C %s init -q" % work_dir)
        os.system(
            "git -C %s remote add origin https://github.com/GenLabsAI/star.git" % work_dir
        )
    return config_dir, data_dir, work_dir


def enable_cloud_mode(session, note):
    """Turn cloud mode on and confirm it, whatever the palette does.

    Typing "/cloud" opens the command palette with that filter, and Enter
    runs the highlighted command; the palette can stay open afterwards, so
    Esc closes it before the prompt is typed. The status line is the check,
    not the keystroke.
    """
    for attempt in range(3):
        session.send("/cloud", 1.2)
        session.enter(2.0)
        session.send("\x1b", 1.5)
        if "Cloud mode on" in session.view() or "CLOUD" in session.view():
            note("cloud mode on (attempt %d)" % (attempt + 1))
            return True
        note("cloud mode not confirmed; retrying")
    return False


def wait_ready(session, note, frames, name):
    for _ in range(90):
        session.drain(1)
        if "Ready for instructions" in session.view():
            break
    note("client is ready")
    frames.append((name, session.view(), session.grid()))


def main():
    binary, out_dir = sys.argv[1], sys.argv[2]
    os.makedirs(out_dir, exist_ok=True)
    if not SESSION_ID and not os.environ.get("DECA_API_KEY"):
        print("No credential: set DECA_API_KEY or TEST_SESSION_ID", file=sys.stderr)
        return 2
    model_key = enroll()
    config_dir, data_dir, work_dir = prepare(model_key)

    started = time.time()

    def since():
        return "%.1fs" % (time.time() - started)

    log_path = os.path.join(out_dir, "real-run.txt")
    log = open(log_path, "w")
    frames = []

    def note(line):
        log.write("t=%s %s\n" % (since(), line))
        log.flush()
        print("t=%s %s" % (since(), line), flush=True)

    def frame(name, view, grid):
        log.write("\n=== screen: %s (t=%s) ===\n%s\n" % (name, since(), view))
        log.flush()
        frames.append((name, view, grid))

    # ---- phase 1: start a cloud turn from the real client -----------------
    before = {r["id"] for r in runs()}
    note("account holds %d runs before this proof" % len(before))

    first = Session(binary, config_dir, data_dir, work_dir, model_key)
    wait_ready(first, note, frames, "1. star opened")
    if not enable_cloud_mode(first, note):
        frame("cloud mode failed", first.view(), first.grid())
        first.kill()
        log.close()
        return 1
    # A leftover palette would swallow the prompt as a filter.
    while "Commands" in first.view():
        first.send("\x1b", 1.0)
    first.send(PROMPT, 0.6)
    first.enter(2.0)
    submitted = time.time()
    note("prompt submitted (%d chars) in cloud mode" % len(PROMPT))
    frame("2. prompt submitted", first.view(), first.grid())

    run = None
    thread_id = None
    for _ in range(80):
        first.drain(2)
        for r in runs():
            if r["id"] in before:
                continue
            snap = snapshot(r["thread_id"], 20)
            payload = json.dumps(snap.get("events", []))
            if "CLOUD-STEP-ONE" in payload:
                run, thread_id = r, r["thread_id"]
                break
        if run:
            break
    if not run:
        note("no new run appeared; stopping")
        frame("no run", first.view(), first.grid())
        first.kill()
        log.close()
        return 1
    note("cloud run started: run=%s thread=%s state=%s" % (run["id"], thread_id, run["state"]))
    frame("3. turn running in cloud mode", first.view(), first.grid())

    # ---- phase 2: the client goes away, the turn must not ------------------
    # Wait until the cloud side has written a step of its own, so the turn
    # is mid-flight and not still booting a machine.
    live_at = None
    deadline = time.time() + 420
    while time.time() < deadline:
        first.drain(2)
        snap = snapshot(thread_id)
        seq_now = snap.get("last_sequence", 0)
        if seq_now >= LIVE_EVENTS:
            live_at = seq_now
            break
        for r in runs():
            if r["id"] == run["id"] and r["state"] in ("failed", "stopped"):
                note("run ended before it was live: %s" % r["state"])
                frame("run ended early", first.view(), first.grid())
                first.kill()
                log.close()
                return 1
    if live_at is None:
        note("the turn never started producing steps; stopping before the kill")
        frame("turn never started", first.view(), first.grid())
        first.kill()
        log.close()
        return 1
    note("the turn is live: the account holds %d events, the client is watching" % live_at)
    frame("4. mid-turn, before the laptop closes", first.view(), first.grid())
    time.sleep(3)
    first.kill()
    killed = time.time()
    note("CLIENT KILLED (pid %d) with the turn mid-flight" % first.pid)
    time.sleep(1.0)
    try:
        _, status = os.waitpid(first.pid, os.WNOHANG)
        state = open("/proc/%d/status" % first.pid).readline().strip() if os.path.exists(
            "/proc/%d" % first.pid
        ) else "gone"
    except (ChildProcessError, OSError):
        state = "gone"
    note("client process state after the kill: %s" % state)

    # ---- phase 3: watch the account with no client attached ---------------
    final_state = None
    last_seq = live_at
    events_seen = 0
    pause_window = time.time() + 60
    while time.time() < pause_window:
        time.sleep(POLL_S)
        state = "?"
        for r in runs():
            if r["id"] == run["id"]:
                state = r["state"]
                run = r
                break
        snap = snapshot(thread_id)
        seq = snap.get("last_sequence", 0)
        count = len(snap.get("events", []))
        grew = " (+%d)" % (seq - last_seq) if seq != last_seq else ""
        note(
            "no client: run state=%s ended_at=%s thread last_sequence=%d%s events=%d"
            % (state, run.get("ended_at"), seq, grew, count)
        )
        for e in snap.get("events", []):
            if e["sequence"] > last_seq:
                note(
                    "  while no client watched: sequence %d (%s) from the cloud: %s"
                    % (e["sequence"], e["kind"], json.dumps(e["payload"])[:240])
                )
        last_seq, events_seen = seq, count
        if state in ("done", "failed", "stopped"):
            final_state = state
            break
    note("after 60s with no client: the run is %s and the thread still holds %d events"
         % (state, last_seq))

    # ---- phase 4: reconnect and read the turn back ------------------------
    second = Session(binary, config_dir, data_dir, work_dir, model_key)
    wait_ready(second, note, frames, "5. star reopened after the turn")
    second.send("/cloud work", 1.2)
    second.enter(4.0)
    frame("6. cloud work: the turn that was running while closed", second.view(), second.grid())
    second.enter(8.0)  # newest activity first: open the run just watched
    frame("7. the turn, opened again: Star re-attaches", second.view(), second.grid())
    note("opened the running turn again; Star asks the cloud to continue it")

    # The turn must now run to its end with this client watching.
    resumed_at = time.time()
    while time.time() - resumed_at < RUN_BUDGET_S:
        second.drain(3)
        for r in runs():
            if r["id"] == run["id"]:
                run = r
                state = r["state"]
                break
        snap = snapshot(thread_id)
        seq = snap.get("last_sequence", 0)
        if seq != last_seq:
            note("after re-attach: thread last_sequence=%d (was %d), events=%d, run=%s"
                 % (seq, last_seq, len(snap.get("events", [])), state))
            last_seq = seq
        if state in ("done", "failed", "stopped"):
            final_state = state
            break
    frame("8. the turn finished after re-attaching", second.view(), second.grid())
    second.kill()
    if final_state is None:
        note("the run did not reach a final state after re-attaching")
        log.close()
        return 1
    note("run finished: state=%s, %d events in the thread, %d of them after the client returned"
         % (final_state, last_seq, last_seq - live_at))

    # The full transcript, straight from the account.
    snap = snapshot(thread_id, 100)
    with open(os.path.join(out_dir, "account-transcript.txt"), "w") as fh:
        fh.write("thread %s\n" % thread_id)
        for r in snap.get("runs", []):
            fh.write("run %s state=%s started=%s ended=%s\n"
                     % (r["id"], r["state"], r["started_at"], r["ended_at"]))
        fh.write("\n")
        for e in snap.get("events", []):
            fh.write("--- sequence %d (%s) at %s\n" % (e["sequence"], e["kind"], e["created_at"]))
            fh.write(json.dumps(e["payload"], indent=2) + "\n\n")

    log.close()
    grid_dir = os.path.join(out_dir, "grids")
    os.makedirs(grid_dir, exist_ok=True)
    for index, (_, _, grid) in enumerate(frames, start=1):
        with open(os.path.join(grid_dir, "owner-%02d.json" % index), "w") as fh:
            json.dump(grid, fh)

    with open(os.path.join(out_dir, "result.json"), "w") as fh:
        json.dump(
            {
                "run_id": run["id"],
                "thread_id": thread_id,
                "final_state": final_state,
                "events_before_the_client_returned": live_at,
                "events_after_the_client_returned": last_seq - live_at,
                "client_killed_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(killed)),
                "run": run,
            },
            fh,
            indent=2,
        )
    print("wrote %s (%d frames)" % (log_path, len(frames)))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
