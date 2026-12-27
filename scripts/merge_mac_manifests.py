#!/usr/bin/env python3
"""Build one latest-mac.yml from the arm64 and x64 macOS manifests.

electron-builder writes a separate latest-mac.yml on each macOS build job, and
both jobs use the same file name. The release job runs this script instead of
publishing either job's default manifest: the merged latest-mac.yml lists both
architectures' files, and electron-updater picks the file for the running
architecture from the files list.
"""

import argparse
import os
import re
import sys


def fail(message):
    print(f"error: {message}", file=sys.stderr)
    sys.exit(1)


def unquote(value):
    value = value.strip()
    if len(value) >= 2 and value[0] == value[-1] and value[0] in "'\"":
        quote = value[0]
        inner = value[1:-1]
        if quote == "'":
            return inner.replace("''", "'")
        return inner.replace('\\"', '"').replace("\\\\", "\\")
    return value


def parse_manifest(path):
    try:
        with open(path, encoding="utf-8") as handle:
            lines = handle.read().splitlines()
    except OSError as exc:
        fail(f"cannot read manifest {path}: {exc}")

    data = {"files": []}
    in_files = False
    current_file = None

    for lineno, raw in enumerate(lines, 1):
        if not raw.strip() or raw.lstrip().startswith("#"):
            continue
        indented = raw[0] in " \t"
        line = raw.strip()

        if not indented:
            in_files = False
            current_file = None
            if line == "files:":
                in_files = True
                continue
            if ":" not in line:
                fail(f"{path}:{lineno}: expected 'key: value'")
            key, value = line.split(":", 1)
            data[key.strip()] = unquote(value)
            continue

        if not in_files:
            fail(f"{path}:{lineno}: unexpected indented line")
        if line.startswith("- "):
            item = line[2:].strip()
            if ":" not in item:
                fail(f"{path}:{lineno}: expected a file field after '- '")
            current_file = {}
            data["files"].append(current_file)
            key, value = item.split(":", 1)
            current_file[key.strip()] = unquote(value)
            continue
        if current_file is None:
            fail(f"{path}:{lineno}: file field outside a list item")
        if ":" not in line:
            fail(f"{path}:{lineno}: expected 'key: value'")
        key, value = line.split(":", 1)
        current_file[key.strip()] = unquote(value)

    return data


def load_arch_manifest(path, arch, archives_dir):
    data = parse_manifest(path)
    version = data.get("version")
    if not version:
        fail(f"{path}: missing version")

    files = data.get("files") or []
    if not files:
        fail(f"{path}: missing files list")

    result = []
    for entry in files:
        url = entry.get("url")
        sha512 = entry.get("sha512")
        size = entry.get("size")
        if not url or not sha512 or not size:
            fail(f"{path}: each file needs url, sha512 and size")
        if os.path.basename(url) != url:
            fail(f"{path}: file url must be a plain file name: {url}")
        if len(sha512) != 88:
            fail(f"{path}: sha512 for {url} is not 88 base64 characters")
        try:
            size_int = int(size)
        except ValueError:
            fail(f"{path}: size for {url} is not an integer: {size}")

        if arch == "arm64" and "arm64" not in url:
            fail(f"{path}: arm64 file name must contain 'arm64': {url}")
        if arch == "x64" and "arm64" in url:
            fail(f"{path}: x64 file name must not contain 'arm64': {url}")

        archive_path = os.path.join(archives_dir, url)
        if not os.path.isfile(archive_path):
            fail(f"archive listed in {path} is missing from {archives_dir}: {url}")
        actual_size = os.path.getsize(archive_path)
        if actual_size != size_int:
            fail(
                f"size mismatch for {url}: manifest says {size_int}, "
                f"archive is {actual_size}"
            )

        result.append({"url": url, "sha512": sha512, "size": size_int})

    extensions = {os.path.splitext(item["url"])[1].lower() for item in result}
    for wanted in (".zip", ".dmg"):
        if wanted not in extensions:
            fail(f"{path}: expected at least one {wanted} file")

    return data, result


def yaml_scalar(value):
    text = str(value)
    if re.fullmatch(r"[A-Za-z0-9._/+=-]+", text):
        return text
    return "'" + text.replace("'", "''") + "'"


def main():
    parser = argparse.ArgumentParser(
        description="Merge arm64 and x64 macOS update manifests."
    )
    parser.add_argument("--arm64", required=True, help="arm64 latest-mac manifest")
    parser.add_argument("--x64", required=True, help="x64 latest-mac manifest")
    parser.add_argument(
        "--archives", required=True, help="directory holding the published archives"
    )
    parser.add_argument("--out", required=True, help="path to write the merged manifest")
    args = parser.parse_args()

    arm64_manifest, arm64_files = load_arch_manifest(
        args.arm64, "arm64", args.archives
    )
    x64_manifest, x64_files = load_arch_manifest(args.x64, "x64", args.archives)

    if arm64_manifest["version"] != x64_manifest["version"]:
        fail(
            "manifest versions differ: "
            f"arm64={arm64_manifest['version']} x64={x64_manifest['version']}"
        )

    merged_files = []
    seen = set()
    # x64 first matches electron-builder's order and gives older readers a
    # stable fallback. electron-updater still filters by architecture.
    for item in x64_files + arm64_files:
        if item["url"] in seen:
            fail(f"duplicate file in merged manifest: {item['url']}")
        seen.add(item["url"])
        merged_files.append(item)

    legacy = next(
        (item for item in merged_files if item["url"].lower().endswith(".zip")),
        merged_files[0],
    )
    release_dates = [
        value
        for value in (x64_manifest.get("releaseDate"), arm64_manifest.get("releaseDate"))
        if value
    ]

    lines = [
        f"version: {yaml_scalar(arm64_manifest['version'])}",
        "files:",
    ]
    for item in merged_files:
        lines.append(f"  - url: {yaml_scalar(item['url'])}")
        lines.append(f"    sha512: {yaml_scalar(item['sha512'])}")
        lines.append(f"    size: {item['size']}")
    lines.append(f"path: {yaml_scalar(legacy['url'])}")
    lines.append(f"sha512: {yaml_scalar(legacy['sha512'])}")
    if release_dates:
        lines.append(f"releaseDate: {yaml_scalar(max(release_dates))}")

    out_dir = os.path.dirname(os.path.abspath(args.out))
    os.makedirs(out_dir, exist_ok=True)
    with open(args.out, "w", encoding="utf-8", newline="\n") as handle:
        handle.write("\n".join(lines) + "\n")

    print(f"wrote {args.out} with {len(merged_files)} files")


if __name__ == "__main__":
    main()
