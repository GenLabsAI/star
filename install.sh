#!/bin/sh
# Install or upgrade Star on macOS or Linux from the latest GitHub release.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/GenLabsAI/star/main/install.sh | sh
#   sh install.sh --tag v0.1.255
#
# Installs star and star-core into ~/bin, verifies the archive against the
# release checksums.txt, and keeps the core in ~/bin/versions/<tag>/star-core.
set -eu

OWNER="GenLabsAI"
REPO="star"
TAG=""
SKIP_UPGRADE=0
INSTALL_DIR="${STAR_INSTALL_DIR:-$HOME/bin}"

usage() {
  cat <<'EOF'
Install or upgrade Star from the latest GitHub release.

Options:
  --tag <tag>      Install this release tag (for example v0.1.255).
  --skip-upgrade   Only install if star is not already in ~/bin.
  -h, --help       Show this help.

Environment:
  STAR_INSTALL_DIR  Install directory (default: $HOME/bin).
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --tag)
      [ $# -ge 2 ] || { echo "error: --tag needs a value" >&2; exit 1; }
      TAG="$2"
      shift 2
      ;;
    --tag=*)
      TAG="${1#--tag=}"
      shift
      ;;
    --skip-upgrade)
      SKIP_UPGRADE=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "error: unknown argument: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

case "$(uname -s)" in
  Linux) OS="linux" ;;
  Darwin) OS="darwin" ;;
  *)
    echo "error: unsupported operating system: $(uname -s)" >&2
    exit 1
    ;;
esac

case "$(uname -m)" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *)
    echo "error: unsupported architecture: $(uname -m)" >&2
    exit 1
    ;;
esac

ASSET="star-$OS-$ARCH.tar.gz"

if [ "$SKIP_UPGRADE" -eq 1 ] && [ -x "$INSTALL_DIR/star" ]; then
  echo "star is already present in $INSTALL_DIR and --skip-upgrade is set; stopping."
  exit 0
fi

mkdir -p "$INSTALL_DIR"
INSTALL_DIR=$(cd "$INSTALL_DIR" && pwd)

fetch() {
  url="$1"
  dest="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 --max-time 300 -o "$dest" "$url"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$dest" "$url"
  else
    echo "error: curl or wget is required" >&2
    exit 1
  fi
}

if [ -z "$TAG" ]; then
  api="https://api.github.com/repos/$OWNER/$REPO/releases/latest"
  body=$(mktemp)
  if fetch "$api" "$body" 2>/dev/null; then
    TAG=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$body" | head -n1)
  fi
  rm -f "$body"
  if [ -z "$TAG" ]; then
    page="https://github.com/$OWNER/$REPO/releases/latest"
    location=$(curl -fsS -o /dev/null -w '%{redirect_url}' --max-time 30 "$page" 2>/dev/null || true)
    TAG=$(printf '%s' "$location" | sed -n 's#.*/releases/tag/\([^/?#]*\).*#\1#p')
  fi
  if [ -z "$TAG" ]; then
    echo "error: could not find the latest release. Rerun with --tag <tag>, for example --tag v0.1.255." >&2
    exit 1
  fi
fi

base="https://github.com/$OWNER/$REPO/releases/download/$TAG"
echo "Installing Star $TAG ($OS $ARCH) into $INSTALL_DIR"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT HUP INT TERM

echo "Downloading $ASSET and checksums.txt"
fetch "$base/$ASSET" "$work/$ASSET"
fetch "$base/checksums.txt" "$work/checksums.txt"

expected=$(grep -E "^[0-9a-fA-F]{64}[[:space:]]+[^[:space:]]*$ASSET$" "$work/checksums.txt" | head -n1 | awk '{print $1}')
if [ -z "$expected" ]; then
  echo "error: checksums.txt has no entry for $ASSET" >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$work/$ASSET" | awk '{print $1}')
else
  actual=$(shasum -a 256 "$work/$ASSET" | awk '{print $1}')
fi
if [ "$actual" != "$expected" ]; then
  echo "error: SHA-256 mismatch for $ASSET" >&2
  echo "  expected: $expected" >&2
  echo "  actual:   $actual" >&2
  exit 1
fi
echo "Checksum OK"

mkdir -p "$work/unpack"
tar -xzf "$work/$ASSET" -C "$work/unpack"
src="$work/unpack/star-$OS-$ARCH"
if [ ! -f "$src/star" ] || [ ! -f "$src/star-core" ]; then
  echo "error: $ASSET did not contain star and star-core" >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR/versions/$TAG"
cp "$src/star" "$INSTALL_DIR/.star.new"
cp "$src/star-core" "$INSTALL_DIR/.star-core.new"
cp "$src/star-core" "$INSTALL_DIR/versions/$TAG/.star-core.new"
chmod 755 "$INSTALL_DIR/.star.new" "$INSTALL_DIR/.star-core.new" "$INSTALL_DIR/versions/$TAG/.star-core.new"
mv "$INSTALL_DIR/.star.new" "$INSTALL_DIR/star"
mv "$INSTALL_DIR/.star-core.new" "$INSTALL_DIR/star-core"
mv "$INSTALL_DIR/versions/$TAG/.star-core.new" "$INSTALL_DIR/versions/$TAG/star-core"
printf '%s\n' "$TAG" > "$INSTALL_DIR/current"

echo "Installed $TAG into $INSTALL_DIR"
case ":$PATH:" in
  *":$INSTALL_DIR:"*) ;;
  *)
    echo "Add $INSTALL_DIR to PATH, or run it with the full path:"
    echo "  export PATH=\"$INSTALL_DIR:\$PATH\""
    ;;
esac
echo "Start Star with: $INSTALL_DIR/star"
if [ "$OS" = "darwin" ]; then
  echo "The build is unsigned. If macOS blocks it, allow it in System Settings > Privacy & Security."
fi
