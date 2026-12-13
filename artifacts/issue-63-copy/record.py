#!/usr/bin/env python3
"""Reproduce issue #63 (copy from the Star TUI) in a real pty.

Star is the real binary built from this worktree. The model behind it is the
scripted local endpoint in stub_model.py, because the proof machine has no
provider credentials. Every byte Star writes is captured, so the OSC 52
sequence it emits (what a remote terminal puts on the clipboard) can be
decoded and checked against what the user asked to copy.

Usage: record.py <scenario> <out-dir>
Scenarios: key-copy, mouse-copy, repeat-copy, resize-copy, all
"""

import fcntl
import json
import os
import re
import select
import struct
import sys
import termios
import time

import pyte

COLS, ROWS = 120, 36
PORT = 8981
HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))

ANSI = re.compile(r"\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07]*\x07|\x1b[()][A-Z0-9]")


class Screen(pyte.Screen):
    """pyte rejects the private SGR Star sends at startup."""

    def select_graphic_rendition(self, *attrs, **kwargs):
        if kwargs.get("private"):
            return
        return super().select_graphic_rendition(*attrs, **kwargs)


class Session:
    def __init__(self, workspace, home):
        self.raw = bytearray()
        self.screen = Screen(COLS, ROWS)
        self.stream = pyte.ByteStream(self.screen)
        env = dict(os.environ)
        env.update(
            {
                "HOME": home,
                "TERM": "xterm-256color",
                "COLORTERM": "truecolor",
                "CLICOLOR_FORCE": "1",
            }
        )
        binary = os.environ.get("STAR_BIN") or os.path.join(REPO, "bin", "star-core")
        pid, fd = os.forkpty()
        if pid == 0:
            os.chdir(workspace)
            os.execvpe(binary, [binary], env)
        fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))
        self.pid, self.fd = pid, fd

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
        self.raw += data
        self.stream.feed(data)
        return True

    def send(self, text):
        os.write(self.fd, text.encode())

    def text(self):
        return "\n".join(self.screen.display)

    def wait_for(self, needle, timeout=30, absent=False):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.pump(0.05):
                break
            if (needle in self.text()) != absent:
                return True
        raise TimeoutError(f"timed out waiting for {needle!r}")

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

    def find(self, needle):
        for y, line in enumerate(self.screen.display):
            x = line.find(needle)
            if x >= 0:
                return x, y
        return None

    def mouse_down(self, x, y):
        self.send(f"\x1b[<0;{x + 1};{y + 1}M")

    def mouse_move(self, x, y):
        self.send(f"\x1b[<32;{x + 1};{y + 1}M")

    def mouse_up(self, x, y):
        self.send(f"\x1b[<0;{x + 1};{y + 1}m")

    def drag(self, x0, y0, x1, y1, steps=8):
        self.mouse_down(x0, y0)
        self.pump(0.05)
        for i in range(1, steps + 1):
            self.mouse_move(
                x0 + (x1 - x0) * i // steps, y0 + (y1 - y0) * i // steps
            )
            self.pump(0.05)
        # Repeat the end point so the selection is anchored there even if the
        # last motion coalesced with the release.
        self.mouse_move(x1, y1)
        self.pump(0.15)
        self.mouse_up(x1, y1)
        self.pump(0.2)

    def shot(self, out_dir, name):
        with open(os.path.join(out_dir, f"{name}.txt"), "w") as f:
            f.write(self.text() + "\n")


def osc52(raw):
    pat = re.compile(rb"\x1b\]52;([cp]);([^\x07\x1b]*)(?:\x07|\x1b\\)")
    out = []
    for m in pat.finditer(bytes(raw)):
        payload = m.group(2)
        if payload == b"?":
            out.append({"offset": m.start(), "query": True})
            continue
        import base64

        try:
            text = base64.b64decode(payload, validate=True).decode(
                "utf-8", "replace"
            )
        except Exception as exc:  # noqa: BLE001
            out.append({"offset": m.start(), "error": str(exc)})
            continue
        out.append(
            {
                "offset": m.start(),
                "base64_len": len(payload),
                "text": text,
            }
        )
    return out


def boot(workspace, home, session=None):
    s = session or Session(workspace, home)
    try:
        s.wait_for("Mock via Mock", timeout=90)
    except TimeoutError:
        with open(os.path.join(HERE, "boot-failure.bin"), "wb") as f:
            f.write(s.raw)
        print(s.text())
        raise
    s.stable(1.0, timeout=60)
    return s


def ask(s, prompt="give me something to copy"):
    s.send(prompt)
    s.pump(0.2)
    s.send("\r")
    s.wait_for("Here is the whole answer", timeout=60)
    s.stable(1.2, timeout=60)


def focus_chat(s):
    s.send("\t")
    s.pump(0.4)


def scenario_key_copy(s, out):
    ask(s)
    s.shot(out, "key-1-reply")
    focus_chat(s)
    s.pump(0.4)
    s.send("c")
    s.stable(0.8)
    s.shot(out, "key-2-after-c")


def scenario_repeat_copy(s, out):
    ask(s)
    focus_chat(s)
    s.pump(0.4)
    s.send("c")
    s.pump(1.0)
    s.shot(out, "repeat-1-first")
    s.send("c")
    s.stable(0.8)
    s.shot(out, "repeat-2-second")


def scenario_mouse_copy(s, out):
    ask(s)
    pos = s.find("Here is the whole answer")
    if pos is None:
        raise RuntimeError("reply not on screen")
    x, y = pos
    s.shot(out, "mouse-1-before")
    s.drag(x, y, min(x + 30, COLS - 2), y + 2)
    s.stable(1.0)
    s.shot(out, "mouse-2-after-drag")


def scenario_resize_copy(s, out):
    ask(s)
    focus_chat(s)
    s.pump(0.4)
    s.send("c")
    s.stable(0.8)
    s.shot(out, "resize-1-copied")
    fcntl.ioctl(
        s.fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS - 10, 0, 0)
    )
    os.kill(s.pid, 28)
    s.stable(1.0)
    s.shot(out, "resize-2-after-resize")


SCENARIOS = {
    "key-copy": scenario_key_copy,
    "repeat-copy": scenario_repeat_copy,
    "mouse-copy": scenario_mouse_copy,
    "resize-copy": scenario_resize_copy,
}


def run(name, workspace, home, root):
    out = os.path.join(root, name)
    os.makedirs(out, exist_ok=True)
    result = {"scenario": name}
    s = None
    try:
        s = boot(workspace, home)
        SCENARIOS[name](s, out)
    finally:
        if s is not None:
            s.shot(out, "final")
            with open(os.path.join(out, "raw.bin"), "wb") as f:
                f.write(s.raw)
            result["osc52"] = osc52(s.raw)
            with open(os.path.join(out, "osc52.json"), "w") as f:
                json.dump(result, f, indent=2)
            os.kill(s.pid, 9)
    return result


def main():
    name = sys.argv[1]
    root = sys.argv[2]
    workspace = os.path.join(root, "workspace")
    home = os.path.join(root, "home")
    names = list(SCENARIOS) if name == "all" else [name]
    for n in names:
        res = run(n, workspace, home, root)
        copies = [c for c in res["osc52"] if "text" in c]
        print(f"== {n}: {len(copies)} OSC 52 text write(s)")
        for c in copies:
            print(
                f"   offset={c['offset']} base64_len={c['base64_len']} "
                f"text_len={len(c['text'])}"
            )
            print("   ---- 8< ----")
            print("\n".join("   " + line for line in c["text"].splitlines()))
            print("   ---- >8 ----")


if __name__ == "__main__":
    main()
