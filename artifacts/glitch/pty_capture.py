#!/usr/bin/env python3
"""Drive a TUI binary in a real pty and dump the screen as text.

Usage:
  python3 artifacts/glitch/pty_capture.py --bin /tmp/star-core --cols 100 --rows 30 \
      --steps "wait:3,send:hello,wait:1,key:ENTER,wait:3" --out-dir /tmp/cap

Each capture step "snap:NAME" writes a pyte screen dump and the raw bytes
received since the previous snap, so a late repaint shows up as a diff.
"""

import argparse
import fcntl
import os
import pty
import select
import signal
import struct
import sys
import termios
import time

import pyte

# pyte rejects private-parameter SGR/CSI sequences that modern CLI apps emit
# (synchronized output, keyboard protocol). They carry no cell content, so
# swallow them instead of aborting the capture.
_orig_sgr = pyte.Screen.select_graphic_rendition


def _tolerant_sgr(self, *args, **kwargs):
    return _orig_sgr(self, *args)


pyte.Screen.select_graphic_rendition = _tolerant_sgr
for _name in (
    "set_mode",
    "reset_mode",
    "set_private_mode",
    "reset_private_mode",
    "save_cursor",
    "restore_cursor",
):
    if hasattr(pyte.Screen, _name):
        _fn = getattr(pyte.Screen, _name)

        def _wrap(fn=_fn):
            def inner(self, *args, **kwargs):
                try:
                    return fn(self, *args, **kwargs)
                except TypeError:
                    return None

            return inner

        setattr(pyte.Screen, _name, _wrap())


def set_size(fd, rows, cols):
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--bin", required=True)
    ap.add_argument("--cols", type=int, default=100)
    ap.add_argument("--rows", type=int, default=30)
    ap.add_argument("--steps", default="wait:3")
    ap.add_argument("--out-dir", default="/tmp/cap")
    ap.add_argument("--cwd", default=os.getcwd())
    ap.add_argument("--home", default="")
    ap.add_argument("--env", action="append", default=[])
    ap.add_argument("--arg", action="append", default=[])
    args = ap.parse_args()
    os.makedirs(args.out_dir, exist_ok=True)

    pid, fd = pty.fork()
    if pid == 0:
        env = dict(os.environ)
        env["TERM"] = "xterm-256color"
        env["COLORTERM"] = "truecolor"
        env.pop("STAR_LAUNCHER_ALT_SCREEN", None)
        if args.home:
            env["HOME"] = args.home
            env["XDG_CONFIG_HOME"] = os.path.join(args.home, ".config")
            env["XDG_DATA_HOME"] = os.path.join(args.home, ".local", "share")
        for kv in args.env:
            k, _, v = kv.partition("=")
            env[k] = v
        os.chdir(args.cwd)
        os.execvpe(args.bin, [args.bin] + args.arg, env)
        os._exit(127)

    set_size(fd, args.rows, args.cols)
    screen = pyte.Screen(args.cols, args.rows)
    stream = pyte.ByteStream(screen)

    raw = bytearray()
    last_snap = bytearray()
    snaps = 0

    def pump(seconds):
        end = time.time() + seconds
        while True:
            remain = end - time.time()
            if remain <= 0:
                return
            r, _, _ = select.select([fd], [], [], min(remain, 0.05))
            if fd in r:
                try:
                    data = os.read(fd, 65536)
                except OSError:
                    return
                if not data:
                    return
                raw.extend(data)
                try:
                    stream.feed(data)
                except Exception:
                    # Unknown private sequence: split and feed byte by byte so
                    # one bad escape cannot lose the rest of the frame.
                    for i in range(len(data)):
                        try:
                            stream.feed(data[i:i + 1])
                        except Exception:
                            pass

    def snap(name):
        nonlocal snaps, last_snap
        path = os.path.join(args.out_dir, f"{snaps:02d}-{name}.txt")
        with open(path, "w", encoding="utf-8") as f:
            for line in screen.display:
                f.write(line.rstrip() + "\n")
        with open(os.path.join(args.out_dir, f"{snaps:02d}-{name}.raw"), "wb") as f:
            f.write(last_snap)
        print(f"== snap {name} ==")
        print("\n".join(l.rstrip() for l in screen.display).rstrip())
        last_snap = bytearray()
        snaps += 1

    for step in args.steps.split(","):
        step = step.strip()
        if not step:
            continue
        cmd, _, arg = step.partition(":")
        if cmd == "wait":
            pump(float(arg))
        elif cmd == "snap":
            snap(arg)
        elif cmd == "send":
            data = arg.encode().decode("unicode_escape").encode()
            os.write(fd, data)
            pump(0.2)
        elif cmd == "key":
            keys = {
                "ENTER": b"\r",
                "TAB": b"\t",
                "ESC": b"\x1b",
                "UP": b"\x1b[A",
                "DOWN": b"\x1b[B",
                "LEFT": b"\x1b[D",
                "RIGHT": b"\x1b[C",
                "PGUP": b"\x1b[5~",
                "PGDN": b"\x1b[6~",
                "CTRL_C": b"\x03",
                "SPACE": b" ",
                "CTRL_T": b"\x14",
                "CTRL_J": b"\n",
                "CTRL_P": b"\x10",
                "CTRL_L": b"\x0c",
                "CTRL_O": b"\x0f",
                "CTRL_D": b"\x04",
                "CTRL_B": b"\x02",
            }
            os.write(fd, keys.get(arg.upper(), arg.encode()))
            pump(0.2)
        elif cmd == "resize":
            c, _, r = arg.partition("x")
            set_size(fd, int(r), int(c))
            screen.resize(int(r), int(c))
            os.kill(pid, signal.SIGWINCH)
            pump(1.5)
        else:
            raise SystemExit(f"unknown step: {step}")

    try:
        os.kill(pid, signal.SIGTERM)
        time.sleep(0.2)
        os.kill(pid, signal.SIGKILL)
    except OSError:
        pass


if __name__ == "__main__":
    main()
