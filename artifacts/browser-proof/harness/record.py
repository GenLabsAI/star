#!/usr/bin/env python3
"""Record the Star TUI driving the browser, without a human at the keyboard.

Star runs on a pty; its real output is captured with timestamps and written as
an asciicast v2 file, which `agg` turns into a GIF. Nothing here draws frames:
the recording is the UI's own byte stream, and the only input is the prompt
typed once the composer is up.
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
CAST = sys.argv[1] if len(sys.argv) > 1 else "/tmp/star-proof/proof.cast"
STAR = sys.argv[2] if len(sys.argv) > 2 else "/tmp/star-proof/star-core"
PROMPT = (
    "Use the browser to verify the login flow at http://127.0.0.1:8799/login "
    "works end to end, then show me a screenshot of the signed-in page."
)
# The composer's status line appears as soon as the TUI is accepting input.
START_MARKER = b"Ready"
# The scripted model's closing sentence, streamed into the transcript.
DONE_MARKER = b"Verified end to end"
STARTUP_TIMEOUT = 60
RUN_TIMEOUT = 240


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
        [STAR],
        stdin=slave, stdout=slave, stderr=slave, env=env, preexec_fn=os.setsid,
    )
    os.close(slave)

    decoder = codecs.getincrementaldecoder("utf-8")(errors="replace")
    events = []
    started = time.time()
    sent_prompt = False
    prompt_at = 0.0
    done_at = None
    text = b""

    def emit(kind, data):
        events.append([round(time.time() - started, 6), kind, data])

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
        if not sent_prompt and START_MARKER in text and elapsed > 5:
            print(f"typing prompt at {elapsed:.1f}s", file=sys.stderr)
            os.write(master, PROMPT.encode() + b"\r")
            emit("i", PROMPT + "\r")
            sent_prompt = True
            prompt_at = time.time()
        # A restored transcript can already contain the marker, and a real
        # run cannot finish within a few seconds of the prompt.
        if sent_prompt and done_at is None and DONE_MARKER in text and time.time() - prompt_at > 8:
            print(f"run finished at {elapsed:.1f}s", file=sys.stderr)
            time.sleep(4)  # let the final frame settle on screen
            # Focus the transcript and expand the last item so the browser
            # steps and their results are readable in the recording, rather
            # than a collapsed "double-click to expand" row.
            os.write(master, b"\t")  # focus the chat
            time.sleep(0.8)
            os.write(master, b"K")  # up one item: select the tool group
            time.sleep(0.8)
            os.write(master, b" ")  # expand it
            time.sleep(2.5)
            done_at = time.time()
        if done_at is not None and time.time() - done_at > 4:
            # End the recording on the transcript. Stop reading first, then
            # kill: Star draws a goodbye banner on SIGTERM, and that banner is
            # not what the user sees when the turn finishes.
            break
        if not sent_prompt and elapsed > STARTUP_TIMEOUT:
            print("timed out waiting for the TUI", file=sys.stderr)
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
            break
        if sent_prompt and done_at is None and elapsed > RUN_TIMEOUT:
            print("timed out waiting for the run to finish", file=sys.stderr)
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
            break

    try:
        os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
    except ProcessLookupError:
        pass

    # Final drain, so the last rendered frame is not lost.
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
