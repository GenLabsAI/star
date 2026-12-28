#!/usr/bin/env python3
"""Unpack Ubuntu 24.04 libraries for Electron and Xvfb into a user sysroot.

Usage: python3 fetch-desktop-libs.py /path/to/sysroot
"""
import lzma
import os
import re
import subprocess
import sys
import urllib.request

ARCHIVE = "http://archive.ubuntu.com/ubuntu"
SUITES = [
    "dists/noble/main/binary-amd64/Packages.xz",
    "dists/noble/universe/binary-amd64/Packages.xz",
    "dists/noble-updates/main/binary-amd64/Packages.xz",
    "dists/noble-updates/universe/binary-amd64/Packages.xz",
]
SEEDS = [
    "xvfb", "xkb-data", "libgtk-3-0t64", "libxss1", "libxtst6",
    "libxinerama1", "libxcursor1", "libxshmfence1", "libsecret-1-0",
    "libnotify4", "libgdk-pixbuf-2.0-0", "libepoxy0", "libwayland-client0",
    "libwayland-cursor0", "libwayland-egl1", "libxfont2", "libfontenc1",
    "libxkbfile1", "libunwind8", "libgcrypt20", "libgpg-error0", "libaudit1",
    "libcap-ng0", "liblzma5", "libsystemd0", "libcap2", "libxmuu1",
    "libgtk-3-common", "libgdk-pixbuf2.0-common", "libnotify-bin",
]
# Base libraries that come from the host and must not be overlaid.
SKIP = {"libc6", "libc-bin", "libgcc-s1", "libstdc++6", "zlib1g", "liblz4-1", "libzstd1"}
# Only main/universe worked before; keep optional package lookups soft.
def load_index():
    index = {}
    for suite in SUITES:
        url = f"{ARCHIVE}/{suite}"
        try:
            raw = urllib.request.urlopen(url, timeout=120).read()
        except Exception as error:
            print(f"skip {suite}: {error}", file=sys.stderr)
            continue
        text = lzma.decompress(raw).decode("utf-8", "replace")
        for stanza in text.split("\n\n"):
            fields = {}
            for line in stanza.splitlines():
                if line.startswith(" ") or ":" not in line:
                    continue
                k, v = line.split(":", 1)
                fields[k] = v.strip()
            name = fields.get("Package")
            if name and fields.get("Filename"):
                index[name] = fields
    return index


def dep_names(fields):
    out = []
    for key in ("Depends", "Pre-Depends"):
        for clause in fields.get(key, "").split(","):
            clause = clause.strip()
            if not clause:
                continue
            alt = clause.split("|")[0].strip()
            name = re.split(r"[ (:]", alt, 1)[0]
            if name:
                out.append(name)
    return out


def main():
    root = sys.argv[1] if len(sys.argv) > 1 else "/tmp/desktop-sysroot"
    index = load_index()
    print(f"{len(index)} packages in index")
    wanted = []
    seen = set()
    queue = [s for s in SEEDS if s in index]
    missing_seeds = [s for s in SEEDS if s not in index]
    if missing_seeds:
        print(f"not in archive: {missing_seeds}", file=sys.stderr)
    while queue:
        name = queue.pop(0)
        if name in seen or name in SKIP:
            continue
        seen.add(name)
        if name not in index:
            print(f"missing dep {name}", file=sys.stderr)
            continue
        wanted.append(name)
        for dep in dep_names(index[name]):
            if dep not in seen and dep not in SKIP:
                queue.append(dep)
    print(f"fetching {len(wanted)} packages")
    os.makedirs(root, exist_ok=True)
    os.makedirs("/tmp/debs-desktop", exist_ok=True)
    lib = os.path.join(root, "usr/lib/x86_64-linux-gnu")
    for name in wanted:
        filename = index[name]["Filename"]
        deb = os.path.join("/tmp/debs-desktop", os.path.basename(filename))
        if not os.path.exists(deb):
            try:
                urllib.request.urlretrieve(f"{ARCHIVE}/{filename}", deb)
            except Exception as error:
                print(f"download failed {name}: {error}", file=sys.stderr)
                continue
        subprocess.run(["dpkg-deb", "-x", deb, root], check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    print(f"LD_LIBRARY_PATH={lib}")


if __name__ == "__main__":
    main()
