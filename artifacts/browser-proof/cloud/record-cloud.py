#!/usr/bin/env python3
"""Record Star's TUI driving a real Deca cloud turn, without a human.

Star runs on a pty; its real byte stream is captured with timestamps and
written as an asciicast v2 file. Nothing here draws frames and nothing is
faked: the only input is the text a user would type (`/cloud`, then the
prompt), and the rest of the recording is the TUI's own output while the
cloud runner works.

The moments a renderer needs (when the prompt went in, when the agent
finished, when the tool result was expanded) are written beside the cast as
JSON, so frames can be chosen by meaning rather than by guessing.
"""

import codecs
import fcntl
import json
import os
import pty
import select
import signal
import sqlite3
import struct
import subprocess
import sys
import termios
import time

COLS = int(os.environ.get("COLS", "188"))
ROWS = int(os.environ.get("ROWS", "50"))
CAST = sys.argv[1] if len(sys.argv) > 1 else "/tmp/star-cloud-proof/proof.cast"
MOMENTS = os.path.splitext(CAST)[0] + "-moments.json"
STAR = sys.argv[2] if len(sys.argv) > 2 else "/tmp/star-cloud-proof/star-core"

# The composer's status line is up once the TUI accepts input.
START_MARKER = b"Ready"
# Star's own store, where the turn's messages land. A tool result carrying an
# image is the signal that the cloud screenshot arrived: it is the exact thing
# this recording exists to show, and unlike a marker in the text it cannot be
# confused with the prompt the recorder typed.
DB_PATH = os.environ.get("CRUSH_DB", "")

PROMPT = (
    "Prove the browser works on this cloud machine. "
    "Step 1: write /tmp/cloud-demo.html with a big heading STAR CLOUD BROWSER, "
    "the output of `date -u`, and three coloured boxes. "
    "Step 2: serve it with `cd /tmp && nohup python3 -m http.server 8000 "
    ">/dev/null 2>&1 &`. "
    "Step 3: use the browser tool (action navigate) to open "
    "http://127.0.0.1:8000/cloud-demo.html. "
    "Step 4: use the browser tool (action screenshot) to capture that page. "
    "Then reply in one sentence describing what the screenshot shows, and end "
    "your reply with the exact line: CLOUD-SHOT-DONE"
)

STARTUP_TIMEOUT = 120
RUN_TIMEOUT = int(os.environ.get("RUN_TIMEOUT", "1500"))


def set_size(fd):
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))


def store_state():
    """Report (image stored, turn finished) from Star's own message store.

    A tool result carrying image bytes is the exact thing this recording
    exists to show, and an assistant message with a terminal finish part
    means the turn is over, so the transcript stops moving. Read-only and
    best-effort: a locked or half-written store reports (False, False) and
    the next tick tries again.
    """
    if not DB_PATH or not os.path.exists(DB_PATH):
        return False, False
    try:
        con = sqlite3.connect(f"file:{DB_PATH}?mode=ro", uri=True, timeout=1)
    except sqlite3.Error:
        return False, False
    image = finished = False
    image_row = 0
    try:
        # The turn is over only at a terminal assistant frame recorded after
        # the tool message that carries the picture. An earlier step finishes
        # with tool_use, which means the model is still working.
        for rowid, role, parts in con.execute(
            "select rowid, role, parts from messages order by rowid"
        ):
            compact = (parts or "").replace(" ", "")
            if role == "tool" and '"mime_type":"image/' in compact:
                image = True
                image_row = rowid
            elif image and role == "assistant" and rowid > image_row:
                for reason in ('"reason":"end_turn"', '"reason":"error"'):
                    if reason in compact:
                        finished = True
                        break
    except sqlite3.Error:
        return image, finished
    finally:
        con.close()
    return image, finished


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
    # The runner will not announce readiness when the ACP init carries a git
    # credential, and cloud turns send one whenever the laptop has it. The
    # proof environment is deliberately credential-free (see run-cloud-proof.sh),
    # so nothing here can pick one up.
    for name in ("GITHUB_TOKEN", "GH_TOKEN", "GIT_ASKPASS", "DECA_GIT_TOKEN"):
        env.pop(name, None)

    proc = subprocess.Popen(
        [STAR],
        stdin=slave, stdout=slave, stderr=slave, env=env, preexec_fn=os.setsid,
    )
    os.close(slave)

    decoder = codecs.getincrementaldecoder("utf-8")(errors="replace")
    events = []
    moments = {}
    started = time.time()
    cloud_sent = False
    prompt_sent = False
    prompt_at = 0.0
    expanded_at = None
    text = b""

    def emit(kind, data):
        events.append([round(time.time() - started, 6), kind, data])

    def send(data, label):
        os.write(master, data)
        emit("i", data.decode("utf-8", "replace"))
        moments[label] = round(time.time() - started, 6)

    def pump(seconds):
        """Keep reading the TUI while a key sequence waits.

        Without this, output produced during a sleep is read later, so the
        cast timestamps the screen after the keys, not each step between them.
        """
        nonlocal text
        end = time.time() + seconds
        while time.time() < end:
            r, _, _ = select.select([master], [], [], 0.1)
            if not r:
                continue
            try:
                chunk = os.read(master, 65536)
            except OSError:
                return
            if not chunk:
                return
            text = (text + chunk)[-400_000:]
            emit("o", decoder.decode(chunk))

    while proc.poll() is None:
        r, _, _ = select.select([master], [], [], 0.2)
        if r:
            try:
                chunk = os.read(master, 65536)
            except OSError:
                break
            if not chunk:
                break
            text = (text + chunk)[-400_000:]
            emit("o", decoder.decode(chunk))

        elapsed = time.time() - started
        if not cloud_sent and START_MARKER in text and elapsed > 5:
            print(f"cloud mode at {elapsed:.1f}s", file=sys.stderr)
            send(b"/cloud\r", "cloud_at")
            cloud_sent = True
            time.sleep(1.5)
            # Enter runs the command; the palette it opened must be closed
            # before the prompt, or the composer keeps filtering it.
            send(b"\x1b", "close_palette_at")
            time.sleep(1.5)
            print(f"prompt at {time.time() - started:.1f}s", file=sys.stderr)
            send(PROMPT.encode() + b"\r", "prompt_at")
            prompt_sent = True
            prompt_at = time.time()
        # The cloud screenshot lands in Star's store as a tool result carrying
        # image bytes; the turn is over once an assistant message closes with
        # a finish part after that. Only then is the transcript still, which is
        # what makes the key sequence below land on the screenshot's row.
        if prompt_sent and expanded_at is None and time.time() - prompt_at > 15:
            image, finished = store_state()
            if image and "image_at" not in moments:
                print(f"screenshot in the store at {time.time() - started:.1f}s", file=sys.stderr)
                moments["image_at"] = round(time.time() - started, 6)
            if image and finished:
                print(f"turn finished at {time.time() - started:.1f}s", file=sys.stderr)
                moments["finished_at"] = round(time.time() - started, 6)
                pump(3)  # let the last frame settle
                # Focus the transcript and step up to the screenshot's row.
                # The block is already collapsed there: header, thumbnail and
                # keys. Then press o (open the full file) and space (expand).
                send(b"\t", "focus_chat_at")
                pump(1.0)
                send(b"K", "select_row_at")
                pump(1.5)
                send(b"o", "open_at")
                pump(2.5)
                send(b" ", "expand_at")
                pump(4.0)
                # One row further up and back down: the viewport follows the
                # selection, so the picture stays in view while it is filmed.
                send(b"K", "scroll_at")
                pump(2.0)
                send(b"J", "scroll_back_at")
                pump(3.0)
                expanded_at = time.time() - started
                moments["expanded_at"] = expanded_at
        if expanded_at is not None and time.time() - started - expanded_at > 8:
            break
        if not cloud_sent and elapsed > STARTUP_TIMEOUT:
            print("timed out waiting for the TUI", file=sys.stderr)
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
            break
        if prompt_sent and expanded_at is None and elapsed > RUN_TIMEOUT:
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
    moments["ended_at"] = round(time.time() - started, 6)
    with open(MOMENTS, "w") as fh:
        json.dump(moments, fh, indent=2)
    print("cast written:", CAST, f"({len(events)} events)", file=sys.stderr)
    print("moments:", json.dumps(moments), file=sys.stderr)
    return 0 if expanded_at is not None else 1


if __name__ == "__main__":
    sys.exit(main())
