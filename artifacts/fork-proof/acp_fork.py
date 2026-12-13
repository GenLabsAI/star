#!/usr/bin/env python3
"""Drive the real `star acp` server over stdio and fork a session through it.

This is the check behind the desktop fork: Star Desktop's ACP library sends
`session/fork`, so this script sends exactly that, the way the desktop does,
and then loads both sessions to show the copy and the untouched source.

It also runs `star run --fork` and shows the answer it gets in the copy.

The model is the scripted local endpoint in stub_model.py, started by
record.sh. Everything else is the real binary.

Usage: acp_fork.py <star-binary> <workspace> <log-path>
"""

import json
import os
import queue
import subprocess
import sys
import threading
import time

QUESTION = "which retry approach should we take for the checkout flow"
FORK_PROMPT = "switch to approach b: use idempotency keys on the charge"

RECORDS = []


def record(kind, **fields):
    RECORDS.append({"kind": kind, "at": time.strftime("%H:%M:%S"), **fields})
    print(f"[{kind}] " + json.dumps(fields, ensure_ascii=False), flush=True)


def run_star(star, workspace, env, *args, timeout=180):
    result = subprocess.run(
        [star, *args],
        cwd=workspace,
        env=env,
        capture_output=True,
        text=True,
        timeout=timeout,
    )
    return result


class ACPClient:
    def __init__(self, star, workspace, env):
        self.proc = subprocess.Popen(
            [star, "acp"],
            cwd=workspace,
            env=env,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            bufsize=1,
        )
        self.next_id = 0
        self.lines = queue.Queue()
        self.notifications = []
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        for line in self.proc.stdout:
            line = line.strip()
            if not line:
                continue
            try:
                self.lines.put(json.loads(line))
            except json.JSONDecodeError:
                continue

    def send(self, method, params):
        self.next_id += 1
        message = {
            "jsonrpc": "2.0",
            "id": self.next_id,
            "method": method,
            "params": params,
        }
        self.proc.stdin.write(json.dumps(message) + "\n")
        self.proc.stdin.flush()
        return self.next_id

    def wait_for(self, want_id, timeout=120):
        deadline = time.time() + timeout
        while time.time() < deadline:
            try:
                message = self.lines.get(timeout=0.2)
            except queue.Empty:
                continue
            if message.get("id") == want_id:
                return message
            if message.get("method") == "session/update":
                self.notifications.append(message)
        raise TimeoutError(f"no answer to request {want_id}")

    def drain(self, quiet=0.6):
        """Keep every update that is already queued behind a response."""
        while True:
            try:
                message = self.lines.get(timeout=quiet)
            except queue.Empty:
                return
            if message.get("method") == "session/update":
                self.notifications.append(message)

    def close(self):
        try:
            self.proc.stdin.close()
        except Exception:
            pass
        try:
            self.proc.wait(timeout=15)
        except subprocess.TimeoutExpired:
            self.proc.kill()


def text_of_update(message):
    update = message.get("params", {}).get("update", {})
    content = update.get("content")
    if isinstance(content, dict) and content.get("type") == "text":
        return content.get("text", "")
    return ""


def main():
    star, workspace, log_path = sys.argv[1:4]
    env = {k: v for k, v in os.environ.items() if k in ("PATH", "TERM", "HOME")}

    # 1. Make a real session with two turns, through `star run`.
    first = run_star(
        star, workspace, env, "run", "--quiet", QUESTION
    )
    record(
        "star-run-first",
        code=first.returncode,
        answer=first.stdout.strip()[:200],
        stderr=first.stderr.strip()[-200:],
    )
    if first.returncode != 0:
        raise SystemExit("the first `star run` failed")

    listing = run_star(star, workspace, env, "session", "list", "--json")
    sessions = json.loads(listing.stdout)
    source = sessions[0]
    record("session-created", uuid=source["uuid"], title=source["title"])

    # 2. Fork it through the ACP call the desktop sends.
    client = ACPClient(star, workspace, env)
    try:
        init_id = client.send("initialize", {"protocolVersion": 1})
        init = client.wait_for(init_id)
        caps = init.get("result", {}).get("agentCapabilities", {})
        fork_cap = caps.get("sessionCapabilities", {}).get("fork")
        record(
            "initialize",
            capability_fork=bool(fork_cap) or fork_cap == {},
            capabilities=caps,
        )
        if "sessionCapabilities" not in caps or "fork" not in caps["sessionCapabilities"]:
            raise SystemExit("Star did not advertise sessionCapabilities.fork")

        fork_id = client.send(
            "session/fork", {"sessionId": source["uuid"], "cwd": workspace}
        )
        forked = client.wait_for(fork_id)
        new_id = forked.get("result", {}).get("sessionId")
        record("session-fork", request=forked, new_session=new_id)
        if not new_id:
            raise SystemExit("session/fork returned no session id")

        # 3. Load the copy and the source, and keep what the server replays.
        client.notifications.clear()
        load_id = client.send("session/load", {"sessionId": new_id, "cwd": workspace, "mcpServers": []})
        client.wait_for(load_id)
        client.drain()
        copy_updates = list(client.notifications)
        copy_text = " ".join(
            text_of_update(m) for m in copy_updates if text_of_update(m)
        )

        client.notifications.clear()
        load_id = client.send("session/load", {"sessionId": source["uuid"], "cwd": workspace, "mcpServers": []})
        client.wait_for(load_id)
        client.drain()
        source_updates = list(client.notifications)
        source_text = " ".join(
            text_of_update(m) for m in source_updates if text_of_update(m)
        )

        record(
            "session-load",
            copy_updates=len(copy_updates),
            copy_has_question=QUESTION in copy_text,
            copy_has_answer_a="Approach A" in copy_text,
            copy_text=copy_text[:400],
            source_updates=len(source_updates),
            source_has_question=QUESTION in source_text,
            source_text=source_text[:400],
            first_copy_update=copy_updates[0] if copy_updates else None,
        )
    finally:
        client.close()

    # 4. `star run --fork` runs its prompt in a copy and leaves the source on A.
    forked_run = run_star(
        star, workspace, env, "run", "--quiet", "--fork", source["uuid"], FORK_PROMPT
    )
    record(
        "star-run-fork",
        code=forked_run.returncode,
        answer=forked_run.stdout.strip()[:200],
        stderr=forked_run.stderr.strip()[-300:],
    )

    listing = run_star(star, workspace, env, "session", "list", "--json")
    after = json.loads(listing.stdout)
    record(
        "sessions-after",
        sessions=[{"uuid": s["uuid"], "title": s["title"]} for s in after],
    )

    with open(log_path, "w") as f:
        json.dump(RECORDS, f, indent=2)
    print(f"wrote {log_path}", flush=True)


if __name__ == "__main__":
    main()
