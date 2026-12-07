#!/usr/bin/env python3
"""Record the Star TUI running one prompt in cloud mode, unattended.

Same mechanism as record.py: Star runs on a pty, its real byte stream is
captured with timestamps into an asciicast v2 file, and nothing here draws
frames. The only difference is the input sequence -- `/cloud on` first, so
the turn goes through the ACP cloud path instead of the local coordinator.
"""

import codecs
import fcntl
import json
import os
import pty
import select
import signal
import struct
import subprocess
import sys
import termios
import time

COLS, ROWS = 200, 50
CAST = sys.argv[1] if len(sys.argv) > 1 else "/tmp/star-cloud-proof/proof.cast"
STAR = sys.argv[2] if len(sys.argv) > 2 else "/tmp/star-cloud-proof/star-core"
DEMO_URL = os.environ.get("ACP_DEMO_URL", "http://127.0.0.1:8799/login")
PROMPT = (
    f"Verify the login flow at {DEMO_URL} end to end with the "
    "browser, then show me a screenshot of the signed-in page."
)
START_MARKER = b"Ready"
CLOUD_MARKER = b"Cloud mode on"
DONE_MARKER = b"Verified end to end"
STARTUP_TIMEOUT = 90
RUN_TIMEOUT = 300


def set_size(fd):
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))


def main():
    master, slave = pty.openpty()
    set_size(slave)
    set_size(master)

    env = dict(
        os.environ,
        TERM="xterm-256color",
        COLORTERM="truecolor",
        COLUMNS=str(COLS),
        LINES=str(ROWS),
    )
    proc = subprocess.Popen(
        [STAR], stdin=slave, stdout=slave, stderr=slave, env=env, preexec_fn=os.setsid
    )
    os.close(slave)

    decoder = codecs.getincrementaldecoder("utf-8")(errors="replace")
    events = []
    started = time.time()
    cloud_typed = False
    prompt_typed = False
    prompt_at = 0.0
    done_at = None
    text = b""

    def emit(kind, data):
        events.append([round(time.time() - started, 6), kind, data])

    def type_input(value):
        os.write(master, value.encode() + b"\r")
        emit("i", value + "\r")

    while proc.poll() is None:
        r, _, _ = select.select([master], [], [], 0.2)
        if r:
            try:
                chunk = os.read(master, 65536)
            except OSError:
                break
            if not chunk:
                break
            text = (text + chunk)[-200_000:]
            emit("o", decoder.decode(chunk))

        elapsed = time.time() - started
        if not cloud_typed and START_MARKER in text and elapsed > 4:
            print(f"enabling cloud mode at {elapsed:.1f}s", file=sys.stderr)
            type_input("/cloud on")
            cloud_typed = True
        if cloud_typed and not prompt_typed and CLOUD_MARKER in text:
            # Typing `/` opens the command palette and running the command
            # leaves it open with the text still in the composer. Dismiss it
            # and clear the line before typing a normal prompt.
            for keys, pause in ((b"\x1b", 0.8), (b"\x15", 0.6)):
                os.write(master, keys)
                emit("i", keys.decode("latin-1"))
                time.sleep(pause)
            print(f"typing the prompt at {elapsed:.1f}s", file=sys.stderr)
            type_input(PROMPT)
            prompt_typed = True
            prompt_at = time.time()
        if prompt_typed and done_at is None and DONE_MARKER in text and time.time() - prompt_at > 5:
            print(f"turn finished at {elapsed:.1f}s", file=sys.stderr)
            time.sleep(4)
            # Focus the transcript and expand the tool group so the browser
            # steps and their results are readable in the recording.
            os.write(master, b"\t")
            time.sleep(0.8)
            os.write(master, b"K")
            time.sleep(0.8)
            os.write(master, b" ")
            time.sleep(2.5)
            done_at = time.time()
        if done_at is not None and time.time() - done_at > 4:
            break
        if not prompt_typed and elapsed > STARTUP_TIMEOUT:
            print("timed out waiting for the TUI", file=sys.stderr)
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
            break
        if prompt_typed and done_at is None and elapsed > RUN_TIMEOUT:
            print("timed out waiting for the cloud turn", file=sys.stderr)
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
            break

    try:
        os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
    except ProcessLookupError:
        pass

    deadline = time.time() + 2
    while time.time() < deadline:
        r, _, _ = select.select([master], [], [], 0.2)
        if not r:
            break
        try:
            chunk = os.read(master, 65536)
        except OSError:
            break
        if not chunk:
            break
        emit("o", decoder.decode(chunk))
    os.close(master)

    with open(CAST, "w") as fh:
        fh.write(json.dumps({
            "version": 2,
            "width": COLS,
            "height": ROWS,
            "timestamp": int(started),
            "env": {"TERM": "xterm-256color", "SHELL": "/bin/bash"},
        }) + "\n")
        for ev in events:
            fh.write(json.dumps(ev) + "\n")
    print("cast written:", CAST, f"({len(events)} events)", file=sys.stderr)
    return 0 if done_at is not None else 1


if __name__ == "__main__":
    sys.exit(main())
