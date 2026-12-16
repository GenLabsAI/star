#!/usr/bin/env bash
# Install or update Star on Linux and macOS.
#
#   curl -fsSL https://github.com/GenLabsAI/star/releases/latest/download/star-install.sh | bash
#
# Downloads the launcher and core archive for this OS and CPU from the latest
# release, verifies the archive against checksums.txt, installs them under
# ~/bin, and adds ~/bin to PATH in the shell profile. Safe to run again.

set -euo pipefail

default_repo="https://github.com/GenLabsAI/star"

fail() {
  printf 'star-install: %s\n' "$*" >&2
  exit 1
}

command -v curl >/dev/null 2>&1 || fail "curl is required"
command -v tar >/dev/null 2>&1 || fail "tar is required"

case "$(uname -s)" in
  Linux) os_name="linux" ;;
  Darwin) os_name="darwin" ;;
  *) fail "unsupported operating system: $(uname -s) (Linux and macOS only)" ;;
esac

case "$(uname -m)" in
  x86_64 | amd64) arch_name="amd64" ;;
  arm64 | aarch64) arch_name="arm64" ;;
  *) fail "unsupported CPU architecture: $(uname -m)" ;;
esac

[ -n "${HOME:-}" ] || fail "HOME is not set"
install_dir="$HOME/bin"
asset_platform="star-$os_name-$arch_name"
asset="$asset_platform.tar.gz"

# STAR_INSTALL_TAG and STAR_INSTALL_BASE_URL let a local test release stand in
# for GitHub without changing the normal path.
if [ -n "${STAR_INSTALL_TAG:-}" ]; then
  tag="$STAR_INSTALL_TAG"
else
  resolved="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$default_repo/releases/latest")" ||
    fail "could not find the latest release at $default_repo/releases/latest"
  tag="${resolved##*/}"
fi
printf '%s' "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' ||
  fail "latest release tag is not valid: $tag"

base_url="${STAR_INSTALL_BASE_URL:-$default_repo/releases/download/$tag}"
base_url="${base_url%/}"
case "$base_url" in
  *://*) ;;
  /*) base_url="file://$base_url" ;;
esac

tmp="$(mktemp -d "${TMPDIR:-/tmp}/star-install.XXXXXX")"
cleanup() {
  rm -rf "$tmp"
}
trap cleanup EXIT

checksums="$tmp/checksums.txt"
archive="$tmp/$asset"
printf 'Downloading Star %s for %s (%s)...\n' "$tag" "$os_name" "$arch_name"
curl -fsSL --connect-timeout 15 --retry 3 --retry-delay 1 \
  "$base_url/checksums.txt" -o "$checksums" ||
  fail "could not download checksums.txt from $base_url"
curl -fsSL --connect-timeout 15 --retry 3 --retry-delay 1 \
  "$base_url/$asset" -o "$archive" ||
  fail "could not download $asset from $base_url"

expected="$(awk -v name="$asset" '{
  file = $2
  sub(/^\*/, "", file)
  sub(/^.*\//, "", file)
  if (file == name && length($1) == 64 && $1 ~ /^[0-9A-Fa-f]+$/) {
    print tolower($1)
    exit
  }
}' "$checksums")"
[ -n "$expected" ] || fail "checksums.txt has no entry for $asset"

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$1" | awk '{print $NF}'
  else
    fail "no SHA-256 tool found (need sha256sum, shasum or openssl)"
  fi
}

printf 'Verifying %s...\n' "$asset"
actual="$(sha256_file "$archive" | tr 'A-F' 'a-f')"
if [ "$actual" != "$expected" ]; then
  fail "checksum mismatch for $asset: expected $expected, got $actual"
fi

mkdir -p "$tmp/extract"
tar -xzf "$archive" -C "$tmp/extract" ||
  fail "could not extract $asset"
launcher_src="$tmp/extract/$asset_platform/star"
core_src="$tmp/extract/$asset_platform/star-core"
[ -f "$launcher_src" ] || fail "$asset has no star launcher"
[ -f "$core_src" ] || fail "$asset has no star-core binary"

mkdir -p "$install_dir/versions"
versions_dir="$install_dir/versions"
rm -rf "$versions_dir/.staging-$tag".*
stage_dir="$(mktemp -d "$versions_dir/.staging-$tag.XXXXXX")"
cp "$core_src" "$stage_dir/star-core"
chmod 755 "$stage_dir/star-core"
version_dir="$versions_dir/$tag"
rm -rf "$version_dir"
mv "$stage_dir" "$version_dir"

tmp_current="$install_dir/.current.tmp.$$"
printf '%s' "$tag" >"$tmp_current"
mv "$tmp_current" "$install_dir/current"

tmp_core="$install_dir/.star-core.tmp.$$"
cp "$core_src" "$tmp_core"
chmod 755 "$tmp_core"
mv "$tmp_core" "$install_dir/star-core"

tmp_star="$install_dir/.star.tmp.$$"
cp "$launcher_src" "$tmp_star"
chmod 755 "$tmp_star"
mv "$tmp_star" "$install_dir/star"

# Record ~/bin on PATH in the profile a new terminal reads. The marker makes a
# second run a no-op.
profile="$HOME/.profile"
case "${SHELL##*/}" in
  zsh) profile="$HOME/.zshrc" ;;
  bash)
    if [ "$os_name" = "darwin" ]; then
      profile="$HOME/.bash_profile"
    else
      profile="$HOME/.bashrc"
    fi
    ;;
esac
marker="# Added by star-install.sh: put Star on PATH"
if [ ! -f "$profile" ] || ! grep -Fq "$marker" "$profile"; then
  printf '\n%s\ncase ":$PATH:" in\n  *":$HOME/bin:"*) ;;\n  *) export PATH="$HOME/bin:$PATH" ;;\nesac\n' "$marker" >>"$profile"
fi

printf '\nInstalled Star %s to %s\n' "$tag" "$install_dir"
printf '  launcher: %s\n' "$install_dir/star"
printf '  core:     %s\n' "$version_dir/star-core"

case ":$PATH:" in
  *":$install_dir:"*) printf '\n%s is already on your PATH. Run: star\n' "$install_dir" ;;
  *)
    printf '\nTo use star in this terminal, run:\n'
    printf '  export PATH="$HOME/bin:$PATH"\n'
    printf 'or open a new terminal (PATH is updated in %s). Then run: star\n' "$profile"
    ;;
esac
