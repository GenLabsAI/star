#!/usr/bin/env python3
"""Drive the real Star TUI in a pty and record what a terminal shows.

This does not build a model of the UI. It forks the actual `star-core`
binary that the launcher exec's, gives it a real pty, resizes that pty,
writes real key bytes, and keeps every byte the program emitted. A pyte
screen is fed the same bytes so labelled stills can be saved and the
renderer can turn the whole session into frames.

Output per run, under the directory given by --out:

  capture.cast        asciicast v2 of the raw pty stream (the authority)
  timeline.json       every key sent and every frame label, with times
  frames/<n>-<label>.txt   the screen at that moment
  meta.json           size, binary, env names (never secret values)

Usage:
  python3 record_tui.py --binary bin/star-core --workdir . \
      --out artifacts/handoff-proof/tui/main --run main
"""

from __future__ import annotations

import argparse
import codecs
import fcntl
import json
import os
import pty
import re
import select
import shutil
import signal
import struct
import sys
import termios
import time

import unicodedata

import pyte
from wcwidth import wcwidth as _wcwidth

# pyte stops drawing a whole run at the first zero-width character that is
# not a Unicode combining mark. Lipgloss puts U+FE0E (text presentation
# selector) around inline code, so a prompt with `code` in it came out with
# the code span erased. A real terminal ignores such selectors; so do we.
_orig_draw = pyte.Screen.draw


def _tolerant_draw(self, data):
    data = "".join(
        ch
        for ch in data
        if not (_wcwidth(ch) == 0 and not unicodedata.combining(ch))
    )
    return _orig_draw(self, data)


pyte.Screen.draw = _tolerant_draw

# pyte's parser rejects a private SGR such as `ESC[?4m`, which lipgloss
# emits for the curly underline. The parameter is not a screen state we
# need, so accept the sequence and apply the plain attribute.
_orig_sgr = pyte.Screen.select_graphic_rendition


def _tolerant_sgr(self, *args, **kwargs):
    kwargs.pop("private", None)
    return _orig_sgr(self, *args, **kwargs)


pyte.Screen.select_graphic_rendition = _tolerant_sgr

def repo_model_base(here):
    """Return the Deca model base URL derived from the repository.

    `internal/cloud/baseurl.go` owns the API host; the model endpoint is the
    `/deca/v1` route on it. Deriving it here means the recording cannot drift
    from the repo's own default, and DECA_AGENT_API_BASE_URL still overrides
    the host exactly as it does for `star cloud`.
    """
    override = os.environ.get("DECA_AGENT_API_BASE_URL", "").strip()
    if override:
        return override.rstrip("/") + "/deca/v1"
    baseurl = os.path.join(here, "..", "..", "..", "internal", "cloud", "baseurl.go")
    with open(os.path.abspath(baseurl), encoding="utf-8") as fh:
        match = re.search(r'DefaultAPIBaseURL\s*=\s*"([^"]+)"', fh.read())
    if not match:
        raise SystemExit("could not read DefaultAPIBaseURL from internal/cloud/baseurl.go")
    return match.group(1).rstrip("/") + "/deca/v1"


VALID_RUNS = ("probe",)


class Recorder:
    def __init__(self, binary, workdir, home, out_dir, width, height, run):
        self.binary = os.path.abspath(binary)
        self.workdir = os.path.abspath(workdir)
        self.home = os.path.abspath(home)
        self.out_dir = os.path.abspath(out_dir)
        self.width = width
        self.height = height
        self.run = run
        self.start = time.time()
        self.events = []
        self.frame_no = 0
        self.raw = bytearray()
        self._decoder = codecs.getincrementaldecoder("utf-8")("replace")
        self.screen = pyte.Screen(width, height)
        self.stream = pyte.ByteStream(self.screen)
        self.fd = None
        self.pid = None
        self.castfh = None

    # ------------------------------------------------------------ setup
    def prepare(self):
        os.makedirs(self.out_dir, exist_ok=True)
        os.makedirs(os.path.join(self.out_dir, "frames"), exist_ok=True)
        config_dir = os.path.join(self.home, ".config", "crush")
        data_dir = os.path.join(self.home, ".local", "share", "crush")
        for d in (config_dir, data_dir):
            os.makedirs(d, exist_ok=True)
        base_url = repo_model_base(os.path.dirname(os.path.abspath(__file__)))
        cfg = {
            "options": {
                "disable_default_providers": True,
                "disable_notifications": True,
                "auto_lsp": False,
            },
            "providers": {
                "deca": {
                    "name": "Deca",
                    "type": "completions",
                    "base_url": base_url,
                    "api_key": "$DECA_API_KEY",
                    "models": [
                        {
                            "id": "deca-2.6-mini",
                            "name": "Deca 2.6 mini",
                            "context_window": 200000,
                        }
                    ],
                }
            },
            "models": {
                "large": {"provider": "deca", "model": "deca-2.6-mini"},
                "small": {"provider": "deca", "model": "deca-2.6-mini"},
            },
        }
        with open(os.path.join(config_dir, "crush.json"), "w") as fh:
            json.dump(cfg, fh, indent=2)
        self.env = {
            **os.environ,
            "HOME": self.home,
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "CRUSH_GLOBAL_CONFIG": config_dir,
            "CRUSH_GLOBAL_DATA": data_dir,
            "DECA_MODEL": "deca-2.6-mini",
            "DECA_MODEL_BASE_URL": base_url,
            "DECA_MODEL_API_KEY": os.environ.get("DECA_API_KEY", ""),
        }
        # The launcher normally does this; running the core directly is the
        # same Bubble Tea program without the splash binary in front of it.
        self.env.pop("STAR_LAUNCHER_ALT_SCREEN", None)
        # Open the cast up front and append every event as it happens, so a
        # machine that dies mid-run still leaves a playable recording.
        self.castfh = open(os.path.join(self.out_dir, "capture.cast"), "w")
        self.castfh.write(
            json.dumps(
                {
                    "version": 2,
                    "width": self.width,
                    "height": self.height,
                    "timestamp": int(self.start),
                    "env": {"TERM": "xterm-256color", "SHELL": "/bin/bash"},
                    "title": f"star handoff tui ({self.run})",
                }
            )
            + "\n"
        )
        self.castfh.flush()

    # ------------------------------------------------------------ pty
    def spawn(self):
        pid, fd = pty.fork()
        if pid == 0:
            try:
                os.chdir(self.workdir)
                argv = [self.binary] + os.environ.get("REC_ARGS", "").split()
                os.execve(self.binary, argv, self.env)
            finally:
                os._exit(127)
        self.pid, self.fd = pid, fd
        self.setsize(self.width, self.height)

    def setsize(self, cols, rows):
        fcntl.ioctl(
            self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0)
        )
        self.screen.resize(lines=rows, columns=cols)
        self.write_cast("r", f"{cols}x{rows}")
        self.width, self.height = cols, rows

    def alive(self):
        try:
            pid, _ = os.waitpid(self.pid, os.WNOHANG)
        except ChildProcessError:
            return False
        return pid == 0

    # ------------------------------------------------------------ io
    def now(self):
        return time.time() - self.start

    def write_cast(self, kind, data):
        if kind == "o":
            self.raw.extend(data)
            # Decode across reads, not per read: a UTF-8 glyph can straddle
            # the 64 KiB read boundary, and decoding each half on its own
            # turns it into replacement characters in the cast the renderer
            # replays (the live pyte screen, fed raw bytes, stays correct).
            text = self._decoder.decode(data)
        else:
            text = data
        event = [round(self.now(), 4), kind, text]
        if self.castfh is not None:
            self.castfh.write(json.dumps(event) + "\n")
            self.castfh.flush()
        self.events.append(event)

    def drain(self, seconds):
        """Read for a bounded time; feed pyte; return False if the child is gone."""
        end = time.time() + seconds
        while time.time() < end:
            try:
                r, _, _ = select.select([self.fd], [], [], 0.05)
            except (OSError, ValueError):
                return False
            if not r:
                continue
            try:
                data = os.read(self.fd, 65536)
            except OSError:
                return False
            if not data:
                return False
            self.write_cast("o", data)
            self.stream.feed(data)
        return True

    def send(self, text, pause=0.35):
        data = text.encode() if isinstance(text, str) else text
        os.write(self.fd, data)
        self.events.append(
            [
                round(self.now(), 4),
                "i",
                data.decode("utf-8", "replace")
                .replace("\x10", "<C-p>")
                .replace("\r", "<Enter>")
                .replace("\x1b", "<Esc>")
                .replace("\x03", "<C-c>"),
            ]
        )
        self.drain(pause)

    def type_text(self, text, per_key=0.035):
        self.events.append([round(self.now(), 4), "i", text])
        for ch in text:
            os.write(self.fd, ch.encode())
            self.drain(per_key)

    def view(self):
        return "\n".join(self.screen.display)

    def last_line(self):
        lines = [ln for ln in self.screen.display if ln.strip()]
        return lines[-1] if lines else ""

    def frame(self, label, note=""):
        self.frame_no += 1
        base = f"{self.frame_no:02d}-{label}"
        text = self.view()
        with open(os.path.join(self.out_dir, "frames", base + ".txt"), "w") as fh:
            fh.write(
                f"{'=' * 78}\nframe {base}  {self.width}x{self.height}  "
                f"t={self.now():.2f}s  {note}\n{'=' * 78}\n{text}\n"
            )
        self.events.append(
            {
                "t": round(self.now(), 4),
                "kind": "frame",
                "label": label,
                "file": f"frames/{base}.txt",
                "size": f"{self.width}x{self.height}",
                "note": note,
                "last_line": self.last_line(),
            }
        )
        self.write_timeline()
        return text

    def wait_for(self, needle, timeout, poll=0.2):
        """Wait until the screen text contains needle; return the view or None."""
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.drain(poll):
                return None
            if needle in self.view():
                return self.view()
        return None

    def wait_for_any(self, needles, timeout, poll=0.25):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.drain(poll):
                return None, self.view()
            view = self.view()
            for needle in needles:
                if needle in view:
                    return needle, view
        return None, self.view()

    def wait_below(self, anchor, needle, timeout, poll=0.25):
        """Wait for needle on a line after the first line containing anchor.

        The prompt itself often contains the word the model is asked to
        answer with, so a plain whole-screen match would fire immediately.
        """
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.drain(poll):
                return None
            lines = self.screen.display
            start = next((i for i, ln in enumerate(lines) if anchor in ln), None)
            if start is None:
                continue
            if any(needle in ln for ln in lines[start + 1 :]):
                return self.view()
        return None

    def wait_until_gone(self, needle, timeout, poll=0.2):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if not self.drain(poll):
                return None
            if needle not in self.view():
                return self.view()
        return ""

    # ------------------------------------------------------------ teardown
    def close(self):
        if self.pid is None:
            return
        try:
            os.kill(self.pid, signal.SIGTERM)
            time.sleep(0.2)
        except ProcessLookupError:
            pass
        self.drain(0.2)
        try:
            os.kill(self.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        try:
            os.waitpid(self.pid, 0)
        except ChildProcessError:
            pass

    def write_outputs(self):
        if self.castfh is not None:
            self.castfh.close()
            self.castfh = None
        meta = {
            "run": self.run,
            "binary": self.binary,
            "workdir": self.workdir,
            "started_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(self.start)),
            "duration_s": round(self.now(), 2),
            "cast_bytes": len(self.raw),
            "env_keys_used": [
                "DECA_API_KEY",
                "DECA_MODEL",
                "DECA_MODEL_BASE_URL",
                "DECA_MODEL_API_KEY",
                "GITHUB_TOKEN",
            ],
        }
        with open(os.path.join(self.out_dir, "meta.json"), "w") as fh:
            json.dump(meta, fh, indent=2)
        self.write_timeline()

    def write_timeline(self):
        with open(os.path.join(self.out_dir, "timeline.json"), "w") as fh:
            json.dump(self.events, fh, indent=2)


def status_snapshot(rec, label, note=""):
    return rec.frame(label, note)


def open_palette(rec):
    rec.send("\x10", 0.8)  # ctrl+p
    rec.frame("palette-open", "Ctrl+P opened the command palette")


def choose(rec, query, label):
    rec.type_text(query)
    rec.drain(0.4)
    rec.frame("palette-" + label, f"palette filtered on {query!r}")
    rec.send("\r", 1.2)
    rec.frame("after-" + label, f"Enter chose the first match for {query!r}")


def run_probe(rec):
    rec.drain(10)
    rec.frame("startup", "first screen after the splash")
    rec.send("\x03", 0.5)
    rec.send("\x03", 0.8)
    rec.drain(1)


def run_main(rec):
    """Hand off, reclaim, bring-back refusal, plus the window sizes."""
    rec.drain(8)
    rec.frame("startup", "local session before any handoff")

    open_palette(rec)
    choose(rec, "handoff", "handoff-cloud")
    ok = rec.wait_for("Working tree published", 180)
    rec.frame(
        "cloud-published" if ok else "cloud-publish-timeout",
        "the publish toast, exactly as it lands",
    )
    # The toast covers the status row while it is up; wait it out so the
    # CLOUD badge the handoff wrote is actually visible.
    rec.drain(6)
    rec.frame("cloud-badge", "CLOUD badge once the toast has cleared")

    open_palette(rec)
    choose(rec, "reclaim", "reclaim")
    ok = rec.wait_for("Reclaimed", 30)
    rec.frame(
        "reclaimed" if ok else "reclaim-timeout",
        "the reclaim toast, exactly as it lands",
    )
    rec.drain(6)
    rec.frame("local-badge", "LOCAL badge once the toast has cleared")

    open_palette(rec)
    choose(rec, "bring back", "bring-back-refused")
    rec.drain(1)
    rec.frame("bring-back-after-reclaim", "bring-back after reclaim is refused")

    # Short terminal: the palette has to leave the status bar readable.
    rec.setsize(100, 24)
    rec.drain(1.5)
    rec.frame("short-100x24", "100x24 with the chat restored")
    open_palette(rec)
    rec.frame("short-palette-100x24", "palette at 100x24 over a 24-row screen")
    rec.send("\x1b", 0.6)

    # A 20-row terminal: the shortest height the palette is allowed to
    # grow into before its own body has to be clipped.
    rec.setsize(80, 20)
    rec.drain(1.5)
    open_palette(rec)
    rec.frame("short-palette-80x20", "palette at 80x20")
    rec.send("\x1b", 0.6)

    # Narrow terminal.
    rec.setsize(64, 40)
    rec.drain(1.5)
    rec.frame("narrow-64x40", "64-column terminal")
    open_palette(rec)
    rec.frame("narrow-palette-64x40", "palette at 64 columns")
    rec.send("\x1b", 0.6)

    rec.setsize(140, 45)
    rec.drain(1.2)
    rec.frame("restored-140x45", "back at 140x45")
    rec.send("\x03", 0.8)
    rec.send("\x03", 1.0)
    rec.drain(1)


PROMPT = "Run `sleep 20; git status --porcelain=v1 | head -5`, then reply exactly DONE."


def run_roundtrip(rec):
    """Hand off, run a cloud tool call, then bring the real tree back."""
    rec.drain(8)
    rec.frame("startup", "local session before the round trip")

    open_palette(rec)
    choose(rec, "handoff", "handoff-cloud")
    ok = rec.wait_for("Working tree published", 180)
    rec.frame(
        "cloud-published" if ok else "cloud-publish-timeout",
        "tree published for the cloud machine",
    )
    if not ok:
        return
    rec.drain(6)
    rec.frame("cloud-badge", "CLOUD badge after the publish toast clears")

    rec.type_text(PROMPT)
    rec.send("\r", 1.5)
    rec.frame("prompt-sent", "the prompt is in the transcript and the turn starts")

    # Sample the live turn. A cold runner may take minutes before the first
    # frame, so this takes a still every 12 seconds rather than guessing
    # from a label; the video carries every frame in between.
    tool_seen = False
    for i in range(1, 11):
        rec.drain(12)
        view = rec.view()
        # The prompt itself mentions sleep 20; a second occurrence means a
        # tool call is showing the same command. A collapsed "Ran 1 command"
        # row is the same signal, and the badge must be on screen too.
        live = (
            view.count("sleep 20") >= 2
            or "Running" in view
            or "Ran " in view
        )
        if not tool_seen and live and "CLOUD" in view:
            rec.frame("cloud-tool-running", "CLOUD badge while a cloud tool call runs")
            rec.setsize(100, 24)
            rec.drain(2)
            rec.frame("cloud-tool-short-100x24", "the same live turn at 100x24")
            rec.setsize(140, 45)
            rec.drain(1)
            tool_seen = True
        else:
            rec.frame(f"cloud-turn-{i:02d}", "a sample of the live cloud turn")
        if tool_seen and i >= 6:
            break

    # Bring Back wakes the cloud machine so its resume hook can publish the
    # return snapshot. A turn that is still streaming is refused, so wait
    # for the input row to say Ready! before asking again. A wake that is
    # accepted can take minutes on a cold machine; wait it out rather than
    # firing a second prompt at the same session.
    returned = False
    for attempt in range(1, 3):
        open_palette(rec)
        choose(rec, "bring back", f"bring-back-{attempt}")
        found, _ = rec.wait_for_any(
            [
                "Working tree brought back",
                "already running",
                "Bringing this session's working tree back",
            ],
            60,
        )
        if found == "Working tree brought back":
            returned = True
            break
        if found == "already running":
            rec.frame(f"bring-back-busy-{attempt}", "the UI refuses while the turn streams")
            for wait_n in range(1, 31):
                rec.drain(20)
                rec.frame(f"wait-turn-{attempt}-{wait_n:02d}", "waiting for the turn to finish")
                view = rec.view()
                if "> Ready!" in view or "Ready?" in view:
                    break
            continue
        # Accepted (or no toast): wait for the snapshot to land.
        for wait_n in range(1, 41):
            rec.drain(25)
            rec.frame(f"bring-back-wait-{attempt}-{wait_n:02d}", "waiting for the return snapshot")
            if "Working tree brought back" in rec.view():
                returned = True
                break
        if returned:
            break

    rec.frame(
        "brought-back" if returned else "bring-back-timeout",
        "return trip applied on the laptop",
    )
    rec.drain(6)
    rec.frame("local-after-return", "LOCAL badge after the return")

    open_palette(rec)
    choose(rec, "reclaim", "reclaim-after-return")
    rec.drain(1)
    rec.frame("reclaim-after-return", "reclaim with the tree already local")

    rec.send("\x03", 0.8)
    rec.send("\x03", 1.0)
    rec.drain(1)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--binary", default="bin/star-core")
    ap.add_argument("--workdir", default=".")
    ap.add_argument("--home", default="")
    ap.add_argument("--out", required=True)
    ap.add_argument("--run", default="main", choices=VALID_RUNS)
    ap.add_argument("--width", type=int, default=140)
    ap.add_argument("--height", type=int, default=45)
    args = ap.parse_args()

    home = args.home or os.path.join(args.out, "home")
    if os.path.isdir(home):
        shutil.rmtree(home)
    os.makedirs(home, exist_ok=True)

    rec = Recorder(
        args.binary, args.workdir, home, args.out, args.width, args.height, args.run
    )
    rec.prepare()
    rec.spawn()
    try:
        {"probe": run_probe}[rec.run](rec)
    finally:
        rec.close()
        rec.write_outputs()
        shutil.rmtree(home, ignore_errors=True)
    print(f"{args.run}: {rec.frame_no} frames, {len(rec.raw)} bytes, {rec.now():.1f}s")
    print(os.path.join(rec.out_dir, "capture.cast"))


if __name__ == "__main__":
    sys.exit(main())
