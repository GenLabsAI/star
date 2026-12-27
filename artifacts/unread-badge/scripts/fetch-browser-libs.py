#!/usr/bin/env python3
"""Unpack the system libraries headless Chromium needs into a user directory.

This machine has no root, so the shared libraries that Playwright's headless
shell links against cannot be installed with apt. They are fetched from the
Ubuntu archive and unpacked into a sysroot instead; run the browser with
LD_LIBRARY_PATH pointing at it.

  python3 fetch-browser-libs.py /tmp/sysroot
"""

import gzip
import io
import lzma
import os
import re
import subprocess
import sys
import urllib.request

ARCHIVE = "http://archive.ubuntu.com/ubuntu"
SUITES = [
    "dists/noble/main/binary-amd64/Packages.xz",
    "dists/noble-updates/main/binary-amd64/Packages.xz",
]
SEEDS = [
    "libnss3", "libnspr4", "libatk1.0-0t64", "libatk-bridge2.0-0t64",
    "libatspi2.0-0t64", "libcups2t64", "libdrm2", "libgbm1",
    "libglib2.0-0t64", "libdbus-1-3", "libx11-6", "libxcomposite1",
    "libxdamage1", "libxext6", "libxfixes3", "libxrandr2", "libxkbcommon0",
    "libpango-1.0-0", "libcairo2", "libasound2t64", "libexpat1", "libxcb1",
    "libxi6", "libxrender1", "libwayland-server0", "libxcb-randr0", "libxau6",
    "libxdmcp6", "libbsd0", "libfontconfig1", "libfreetype6",
    "libharfbuzz0b", "libgraphite2-3", "libbrotli1", "libpng16-16t64",
    "libpixman-1-0", "libthai0", "libdatrie1", "libfribidi0",
    "fonts-dejavu-core",
]


def package_index():
    index = {}
    for suite in SUITES:
        url = f"{ARCHIVE}/{suite}"
        try:
            raw = urllib.request.urlopen(url, timeout=120).read()
        except Exception as error:  # noqa: BLE001
            print(f"skip {suite}: {error}", file=sys.stderr)
            continue
        text = lzma.decompress(raw).decode("utf-8", "replace")
        for stanza in text.split("\n\n"):
            fields = {}
            for line in stanza.splitlines():
                if line.startswith(" ") or ":" not in line:
                    continue
                key, value = line.split(":", 1)
                fields[key] = value.strip()
            name = fields.get("Package")
            filename = fields.get("Filename")
            if not name or not filename:
                continue
            # noble-updates wins over noble for the same name.
            index.setdefault(name, filename)
    return index


def wanted(index):
    missing = [name for name in SEEDS if name not in index]
    if missing:
        raise SystemExit(f"not in the archive: {', '.join(missing)}")
    return list(SEEDS)


def main():
    root = sys.argv[1] if len(sys.argv) > 1 else "/tmp/sysroot"
    index = package_index()
    print(f"{len(index)} packages in the archive index")
    names = wanted(index)
    os.makedirs(root, exist_ok=True)
    os.makedirs(os.path.join(root, "debs"), exist_ok=True)
    for name in names:
        deb = os.path.join(os.path.join(root, "debs"), os.path.basename(index[name]))
        if not os.path.exists(deb):
            url = f"{ARCHIVE}/{index[name]}"
            print(f"fetch {name}")
            urllib.request.urlretrieve(url, deb)
        subprocess.run(["dpkg-deb", "-x", deb, root], check=True)
    lib = os.path.join(root, "usr/lib/x86_64-linux-gnu")
    print(f"LD_LIBRARY_PATH={lib}")


if __name__ == "__main__":
    main()
