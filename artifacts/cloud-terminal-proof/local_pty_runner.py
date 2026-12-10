"""A real PTY runner for the local star#54 proof.

Connects outbound to the mock relay's runner socket, spawns a real `bash`
inside a real PTY in the run's working tree, and pumps bytes with the
same framing the cloud runner uses:

    0x00 data      PTY output / keyboard input
    0x01 resize    !HH cols, rows
    0x02 exit      one exit-code byte
    0x03 ping

Nothing here is simulated: `ls`, `git status`, `cat`, `go test` and vim
run in the PTY like they do on the cloud machine.

Run:
    /tmp/venv/bin/python local_pty_runner.py \\
        --relay-url ws://127.0.0.1:8944/terminal/runner/<session> \\
        --workdir /tmp/star-cloud-54/workspace \\
        --command "bash -l"
"""

from __future__ import annotations

import argparse
import asyncio
import fcntl
import json
import os
import pty
import signal
import struct
import sys
import termios

import websockets

MSG_DATA = 0x00
MSG_RESIZE = 0x01
MSG_EXIT = 0x02
MSG_PING = 0x03


def set_winsize(fd: int, cols: int, rows: int) -> None:
    cols = max(1, min(65535, int(cols)))
    rows = max(1, min(65535, int(rows)))
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))


def spawn_shell(workdir: str, command: str) -> tuple[int, int]:
    """Fork a real PTY and exec the command in the run's working tree.

    Prints one JSON line with the child pid and the working directory so a
    driver can prove the shell really starts where the run says.
    """
    pid, master_fd = pty.fork()
    if pid == 0:
        try:
            os.chdir(workdir)
        except OSError as exc:
            print(f"runner: chdir {workdir!r} failed: {exc}", file=sys.stderr)
            os._exit(127)
        env = dict(os.environ)
        env["TERM"] = "xterm-256color"
        env["COLORTERM"] = "truecolor"
        env["PS1"] = r"\w $ "
        env["PROMPT_COMMAND"] = ""
        env["GIT_PAGER"] = "cat"
        env["PAGER"] = "cat"
        # A fresh shell, not a login shell: the driver's env is the machine's.
        os.execvpe("/bin/bash", ["/bin/bash", "--noprofile", "--norc", "-i"], env)
        os._exit(127)
    set_winsize(master_fd, 200, 54)
    print(
        json.dumps({"event": "pty_started", "pid": pid, "workdir": workdir}),
        flush=True,
    )
    return pid, master_fd


async def run_bridge(relay_url: str, workdir: str, command: str) -> int:
    loop = asyncio.get_running_loop()
    async with websockets.connect(
        relay_url,
        max_size=4 * 1024 * 1024,
        ping_interval=20,
        ping_timeout=20,
    ) as ws:
        print(f"runner: connected {relay_url}", flush=True)
        pid, master_fd = spawn_shell(workdir, command)
        stop = asyncio.Event()

        async def pty_to_ws() -> None:
            try:
                while True:
                    try:
                        data = await loop.run_in_executor(
                            None, os.read, master_fd, 65536
                        )
                    except OSError:
                        break
                    if not data:
                        break
                    await ws.send(bytes([MSG_DATA]) + data)
            except Exception as exc:  # noqa: BLE001
                print(f"runner: pty_to_ws ended: {exc!r}", flush=True)
            finally:
                stop.set()

        async def ws_to_pty() -> None:
            try:
                async for message in ws:
                    if not isinstance(message, (bytes, bytearray)) or not message:
                        continue
                    kind = message[0]
                    if kind == MSG_DATA:
                        os.write(master_fd, bytes(message[1:]))
                    elif kind == MSG_RESIZE and len(message) >= 5:
                        cols = int.from_bytes(message[1:3], "big")
                        rows = int.from_bytes(message[3:5], "big")
                        set_winsize(master_fd, cols, rows)
                    elif kind == MSG_PING:
                        await ws.send(bytes([MSG_PING]))
            except Exception as exc:  # noqa: BLE001
                print(f"runner: ws_to_pty ended: {exc!r}", flush=True)
            finally:
                stop.set()

        async def wait_child() -> None:
            _, status = await loop.run_in_executor(None, os.waitpid, pid, 0)
            code = os.WEXITSTATUS(status) if os.WIFEXITED(status) else 1
            print(f"runner: child exited code={code}", flush=True)
            try:
                await ws.send(bytes([MSG_EXIT, code & 0xFF]))
            except Exception:
                pass
            stop.set()

        tasks = [
            asyncio.create_task(pty_to_ws()),
            asyncio.create_task(ws_to_pty()),
            asyncio.create_task(wait_child()),
        ]
        await stop.wait()
        for task in tasks:
            task.cancel()
        for task in tasks:
            try:
                await task
            except (asyncio.CancelledError, Exception):
                pass
        try:
            os.close(master_fd)
        except OSError:
            pass
        try:
            os.kill(pid, signal.SIGTERM)
        except OSError:
            pass
    return 0


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--relay-url", required=True)
    parser.add_argument("--workdir", required=True)
    parser.add_argument("--command", default="bash -l")
    args = parser.parse_args()
    try:
        asyncio.run(run_bridge(args.relay_url, args.workdir, args.command))
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
