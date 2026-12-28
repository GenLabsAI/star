#!/bin/sh
# Hand-run check for scripts/merge_mac_manifests.py using fake per-arch data.
# Not part of the CI test suite.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

archives="$tmp/archives"
mkdir -p "$archives"

# 86 characters plus "==" is the base64 length of a SHA-512 digest.
sha_x64_zip='AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=='
sha_x64_dmg='BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=='
sha_arm64_zip='CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC=='
sha_arm64_dmg='DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD=='

make_archive() {
    # First argument is the size in bytes, second is the file path.
    printf '%*s' "$1" '' > "$2"
}

make_archive 111 "$archives/Star-Desktop-9.9.9-x64-mac.zip"
make_archive 222 "$archives/Star-Desktop-9.9.9-x64.dmg"
make_archive 333 "$archives/Star-Desktop-9.9.9-arm64-mac.zip"
make_archive 444 "$archives/Star-Desktop-9.9.9-arm64.dmg"

cat > "$tmp/latest-mac-x64.yml" <<EOF
version: 9.9.9
files:
  - url: Star-Desktop-9.9.9-x64-mac.zip
    sha512: $sha_x64_zip
    size: 111
  - url: Star-Desktop-9.9.9-x64.dmg
    sha512: $sha_x64_dmg
    size: 222
path: Star-Desktop-9.9.9-x64-mac.zip
sha512: $sha_x64_zip
releaseDate: '2026-01-01T00:00:00.000Z'
EOF

cat > "$tmp/latest-mac-arm64.yml" <<EOF
version: 9.9.9
files:
  - url: Star-Desktop-9.9.9-arm64-mac.zip
    sha512: $sha_arm64_zip
    size: 333
  - url: Star-Desktop-9.9.9-arm64.dmg
    sha512: $sha_arm64_dmg
    size: 444
path: Star-Desktop-9.9.9-arm64-mac.zip
sha512: $sha_arm64_zip
releaseDate: '2026-01-01T00:00:01.000Z'
EOF

python3 "$root/scripts/merge_mac_manifests.py" \
    --arm64 "$tmp/latest-mac-arm64.yml" \
    --x64 "$tmp/latest-mac-x64.yml" \
    --archives "$archives" \
    --out "$tmp/latest-mac.yml"

cat "$tmp/latest-mac.yml"

expect_line() {
    if ! grep -Fqx -- "$1" "$tmp/latest-mac.yml"; then
        echo "missing expected line: $1" >&2
        exit 1
    fi
}

expect_line "version: 9.9.9"
expect_line "  - url: Star-Desktop-9.9.9-x64-mac.zip"
expect_line "    sha512: $sha_x64_zip"
expect_line "    size: 111"
expect_line "  - url: Star-Desktop-9.9.9-x64.dmg"
expect_line "    sha512: $sha_x64_dmg"
expect_line "    size: 222"
expect_line "  - url: Star-Desktop-9.9.9-arm64-mac.zip"
expect_line "    sha512: $sha_arm64_zip"
expect_line "    size: 333"
expect_line "  - url: Star-Desktop-9.9.9-arm64.dmg"
expect_line "    sha512: $sha_arm64_dmg"
expect_line "    size: 444"
expect_line "path: Star-Desktop-9.9.9-x64-mac.zip"
expect_line "sha512: $sha_x64_zip"
expect_line "releaseDate: '2026-01-01T00:00:01.000Z'"

echo "OK: merged latest-mac.yml has both architectures"
