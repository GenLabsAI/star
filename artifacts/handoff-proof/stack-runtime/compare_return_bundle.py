#!/usr/bin/env python3
"""Compare a laptop tree with the return bundle a cloud machine published.

The return ref is a bundle-only commit: the tracked deltas live in
`.star/handoff/tree.pack` (a git pack) and the untracked files live in
`.star/handoff/untracked.tar`. This module reads both and compares their
content hashes with the laptop's files, so the result does not depend on
reading the screen.

Usage:
  python3 compare_return_bundle.py --workdir /tmp/tui-laptop \
      --handoff-id ho_d07e92dc9 --out artifacts/handoff-proof/stack-runtime/run2 \
      --before-json artifacts/handoff-proof/stack-runtime/run2/laptop-before.json
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import shutil
import subprocess
import sys
import tarfile
import tempfile


def git(workdir: str, *args: str) -> str:
    out = subprocess.run(
        ["git", *args], cwd=workdir, capture_output=True, text=True
    )
    return out.stdout


def tree_state(workdir: str) -> dict:
    """Porcelain plus a hash per dirty path, from the laptop's own git."""
    porcelain = git(workdir, "status", "--porcelain=v1", "--untracked-files=all")
    entries = []
    for line in porcelain.splitlines():
        if not line.strip():
            continue
        path = line[3:]
        if " -> " in path:
            path = path.split(" -> ", 1)[1]
        path = path.strip().strip('"')
        full = os.path.join(workdir, path)
        entry = {"porcelain": line, "path": path}
        if os.path.isfile(full):
            entry["git_blob"] = git(workdir, "hash-object", path).strip()
            with open(full, "rb") as fh:
                data = fh.read()
            entry["sha256"] = hashlib.sha256(data).hexdigest()
            entry["bytes"] = len(data)
        else:
            entry["state"] = "deleted-or-missing"
        entries.append(entry)
    return {
        "head": git(workdir, "rev-parse", "HEAD").strip(),
        "porcelain": porcelain,
        "entries": entries,
    }


def write_state(path: str, state: dict) -> None:
    with open(path, "w") as fh:
        fh.write("== git rev-parse HEAD ==\n" + state["head"] + "\n")
        fh.write("\n== git status --porcelain=v1 --untracked-files=all ==\n")
        fh.write(state["porcelain"] or "(clean)\n")
        fh.write("\n== per-path hashes ==\n")
        for e in state["entries"]:
            if "git_blob" in e:
                fh.write(
                    f"{e['git_blob']}  sha256:{e['sha256']}  {e['bytes']}B  "
                    f"{e['path']}\n"
                )
            else:
                fh.write(f"{'-' * 40}  {e['state']}  {e['path']}\n")


def return_refs(workdir: str) -> set[str]:
    out = git(workdir, "ls-remote", "--heads", "origin", "refs/heads/star/return/*")
    return {
        ln.split("\t", 1)[1].strip()
        for ln in out.splitlines()
        if "\t" in ln
    }


def resolve_ref(workdir: str, short_id: str) -> str:
    """The toast prints a short id; the ref carries the full one."""
    if not short_id:
        return ""
    for candidate in sorted(return_refs(workdir)):
        if candidate.rsplit("/", 1)[-1].startswith(short_id):
            return candidate
    return ""


def unpack_tree_pack(pack: str, scratch: str) -> dict[str, str]:
    """Return path -> blob id for every path the pack can resolve.

    The pack is thin: it carries the dirty blobs plus the trees above them,
    and refers to base trees it does not contain. Walking it breadth-first
    and skipping a tree that cannot be read still resolves every path the
    snapshot actually stores.
    """
    repo = os.path.join(scratch, "packrepo")
    packdir = os.path.join(repo, ".git", "objects", "pack")
    os.makedirs(packdir, exist_ok=True)
    subprocess.run(["git", "init", "-q", repo], check=True)
    shutil.copy(pack, os.path.join(packdir, "pack-snapshot.pack"))
    subprocess.run(
        ["git", "index-pack", ".git/objects/pack/pack-snapshot.pack"],
        cwd=repo, capture_output=True, check=True,
    )
    objects = subprocess.run(
        ["git", "cat-file", "--batch-all-objects", "--batch-check=%(objectname) %(objecttype)"],
        cwd=repo, capture_output=True, text=True, check=True,
    ).stdout.splitlines()
    roots = [line.split()[0] for line in objects if line.split()[1] == "tree"]
    paths: dict[str, str] = {}
    queue = [(oid, "") for oid in roots]
    seen: set[str] = set()
    while queue:
        oid, prefix = queue.pop(0)
        if oid in seen:
            continue
        seen.add(oid)
        listing = subprocess.run(
            ["git", "ls-tree", oid], cwd=repo, capture_output=True, text=True,
        )
        if listing.returncode != 0:
            continue
        for entry in listing.stdout.splitlines():
            meta, name = entry.split("\t", 1)
            _mode, kind, sha = meta.split()
            path = prefix + name
            if kind == "tree":
                queue.append((sha, path + "/"))
            elif kind == "blob":
                paths.setdefault(path, sha)
    return paths


def compare(workdir: str, out_dir: str, handoff_id: str, before: dict) -> bool:
    after = tree_state(workdir)
    refs_after = return_refs(workdir)
    ref = resolve_ref(workdir, handoff_id)
    lines: list[str] = []
    ok = True

    lines.append("== outbound handoff id ==")
    lines.append(handoff_id or "(none parsed from the publish toast)")
    lines.append("resolved return ref: " + (ref or "(none)"))
    lines.append("")
    lines.append("== laptop porcelain before the trip ==")
    lines.append(before["porcelain"] or "(clean)")
    lines.append("")
    lines.append("== laptop porcelain after the trip ==")
    lines.append(after["porcelain"] or "(clean)")
    lines.append("")

    cloud_paths = {"NOTES.md", "cloud-note.txt"}
    for path in sorted(cloud_paths):
        present = os.path.isfile(os.path.join(workdir, path))
        lines.append(
            f"cloud edit path {path}: "
            + ("present on the laptop" if present else "MISSING on the laptop")
        )
        ok = ok and present

    after_by_path = {e["path"]: e for e in after["entries"]}
    before_paths = {e["path"] for e in before["entries"]}

    if not ref:
        lines.append("\n(no return ref matched the handoff id)")
        return finish(lines, out_dir, False)

    scratch = tempfile.mkdtemp(prefix="return-bundle-")
    try:
        lines.append(f"\n== return ref {ref} ==")
        fetch = subprocess.run(
            ["git", "fetch", "--quiet", "origin", ref + ":refs/remotes/star-verify-return"],
            cwd=workdir, capture_output=True, text=True,
        )
        if fetch.returncode != 0:
            lines.append("fetch failed: " + (fetch.stderr or "").strip())
            return finish(lines, out_dir, False)
        lines.append("fetch: ok")
        commit = git(workdir, "rev-parse", "refs/remotes/star-verify-return").strip()
        lines.append("return commit: " + commit)
        lines.append("return commit subject: " + git(workdir, "log", "-1", "--format=%s", commit).strip())

        archive = subprocess.run(
            ["git", "archive", "refs/remotes/star-verify-return", ".star/handoff"],
            cwd=workdir, capture_output=True,
        )
        if archive.returncode != 0:
            lines.append("archive failed: " + archive.stderr.decode()[:300])
            return finish(lines, out_dir, False)
        tar = os.path.join(scratch, "bundle.tar")
        with open(tar, "wb") as fh:
            fh.write(archive.stdout)
        with tarfile.open(tar) as tf:
            tf.extractall(scratch)
        bundle = os.path.join(scratch, ".star", "handoff")
        lines.append("bundle files: " + ", ".join(sorted(os.listdir(bundle))))

        # Tracked deltas: the packed tree carries the cloud machine's blobs.
        packed = unpack_tree_pack(os.path.join(bundle, "tree.pack"), scratch)
        untracked_now = {
            p for p, e in after_by_path.items()
            if e.get("porcelain", "").startswith("??")
        }
        lines.append("\n== tracked paths: laptop git blob vs the packed cloud tree ==")
        for path in sorted((before_paths | cloud_paths) - untracked_now):
            lap = after_by_path.get(path, {})
            cloud = packed.get(path)
            if cloud is None:
                lines.append(f"  {path}: absent from the return tree")
                ok = False
                continue
            match = lap.get("git_blob") == cloud
            ok = ok and match
            lines.append(
                f"  {path}: laptop {lap.get('git_blob')} / cloud {cloud} "
                + ("MATCH" if match else "MISMATCH")
            )

        # Untracked files travel as a tar of exact bytes.
        untracked = os.path.join(scratch, "untracked")
        os.makedirs(untracked, exist_ok=True)
        with tarfile.open(os.path.join(bundle, "untracked.tar")) as tf:
            tf.extractall(untracked)
        listed = []
        list_path = os.path.join(bundle, "untracked.list")
        if os.path.isfile(list_path):
            listed = [
                ln.strip() for ln in open(list_path).read().splitlines() if ln.strip()
            ]
        lines.append("\n== untracked paths: laptop sha256 vs the cloud tar ==")
        lines.append("  untracked.list: " + ", ".join(listed))
        for path in sorted(set(listed) | (cloud_paths & untracked_now)):
            src = os.path.join(untracked, path)
            if not os.path.isfile(src):
                lines.append(f"  {path}: absent from untracked.tar")
                ok = False
                continue
            with open(src, "rb") as fh:
                cloud_sha = hashlib.sha256(fh.read()).hexdigest()
            lap = after_by_path.get(path, {})
            match = lap.get("sha256") == cloud_sha
            ok = ok and match
            lines.append(
                f"  {path}: laptop {lap.get('sha256')} / cloud {cloud_sha} "
                + ("MATCH" if match else "MISMATCH")
            )
    finally:
        shutil.rmtree(scratch, ignore_errors=True)

    lines.append("\n== return refs after the trip ==")
    lines.extend(sorted(refs_after) or ["(none)"])
    return finish(lines, out_dir, ok)


def finish(lines: list[str], out_dir: str, ok: bool) -> bool:
    lines.append("")
    lines.append("RESULT: " + ("PASS" if ok else "FAIL"))
    with open(os.path.join(out_dir, "hash-compare.txt"), "w") as fh:
        fh.write("\n".join(lines) + "\n")
    return ok


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--workdir", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--handoff-id", required=True)
    ap.add_argument("--before-json", required=True)
    args = ap.parse_args()
    before = json.load(open(args.before_json))
    ok = compare(args.workdir, args.out, args.handoff_id, before)
    print("hash comparison: " + ("PASS" if ok else "FAIL"))
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
