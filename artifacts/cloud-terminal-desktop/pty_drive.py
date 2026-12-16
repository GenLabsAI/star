"""Drive `star cloud-terminal` in a real pty and print what the shell answers.

Used to check the bridge before the desktop app is put in front of it: if the
answers come from the cloud machine, the desktop app's terminal will show the
same bytes.
"""

import os, pty, re, select, sys, time

env = dict(os.environ)
env["HOME"] = "/tmp/starhome"
env["TERM"] = "xterm-256color"
os.makedirs("/tmp/starhome", exist_ok=True)

cmd = ["/tmp/star-bin", "cloud-terminal", "--name", "Issue 54 live test"]

pid, fd = pty.fork()
if pid == 0:
    os.execvpe(cmd[0], cmd, env)

buf = b""
steps = [
    "hostname",
    "pwd",
    "uname -a",
    "whoami",
    "ls -a /agent 2>/dev/null | head",
    "ls",
    "echo DONE-54",
    "exit",
]
prompt_seen = False
sent = 0
deadline = time.time() + 230
last = time.time()
while time.time() < deadline:
    r, _, _ = select.select([fd], [], [], 1.0)
    if r:
        try:
            chunk = os.read(fd, 65536)
        except OSError:
            break
        if not chunk:
            break
        buf += chunk
        last = time.time()
        clean = re.sub(r"\x1b\[[0-9;?]*[a-zA-Z]", "", buf.decode("utf-8", "replace"))
        if clean.strip():
            lines = [ln for ln in clean.splitlines() if ln.strip()]
            if lines and re.search(r"[#$]\s*$", lines[-1]):
                prompt_seen = True
    else:
        clean = re.sub(r"\x1b\[[0-9;?]*[a-zA-Z]", "", buf.decode("utf-8", "replace"))
        quiet = time.time() - last
        ready = prompt_seen or quiet > 5
        if ready and sent < len(steps):
            os.write(fd, (steps[sent] + "\n").encode())
            sent += 1
            prompt_seen = False
            last = time.time()
        elif sent >= len(steps):
            break
    if sent >= len(steps) and b"Star cloud terminal closed" in buf:
        break

try:
    os.close(fd)
except OSError:
    pass
try:
    os.waitpid(pid, 0)
except OSError:
    pass

text = buf.decode("utf-8", "replace")
text = re.sub(r"\x1b\[[0-9;?]*[a-zA-Z]", "", text)
text = re.sub(r"\x1b\][^\x07]*\x07", "", text)
sys.stdout.write(text)
sys.stdout.write("\n\n=== steps sent: %d ===\n" % sent)
