---
title: Installation
summary: Install Star on Windows, macOS or Linux from a release archive.
description: Install Star on Windows with star-install.ps1 or the release zip, and on macOS or Linux from the release archives.
tags: Installation, Windows, macOS, Linux, Releases
---

Star is two files: `star.exe` (the launcher) and `star-core.exe` (the Go core) on
Windows, or `star` and `star-core` on macOS and Linux. Releases publish both
together for Windows (amd64), Linux (amd64 and arm64) and macOS (amd64 and
arm64), plus `checksums.txt`.

| Platform | Archive | Binaries inside |
| -------- | ------- | --------------- |
| Windows | `star-windows-amd64.zip` | `star.exe`, `star-core.exe` |
| Linux amd64 / arm64 | `star-linux-amd64.tar.gz`, `star-linux-arm64.tar.gz` | `star`, `star-core` |
| macOS amd64 / arm64 | `star-darwin-amd64.tar.gz`, `star-darwin-arm64.tar.gz` | `star`, `star-core` |

## Windows

The recommended way is the install script in this repository. It resolves the
latest release, verifies the SHA-256 checksum, puts `star.exe` and
`star-core.exe` in `%USERPROFILE%\bin`, copies the core to
`%USERPROFILE%\bin\versions\<tag>\star-core.exe`, and adds
`%USERPROFILE%\bin` to your user PATH if it is missing.

```powershell
Invoke-WebRequest "https://raw.githubusercontent.com/GenLabsAI/star/main/star-install.ps1" -OutFile "$env:TEMP\star-install.ps1"
powershell -ExecutionPolicy Bypass -File "$env:TEMP\star-install.ps1"
```

Open a **new** terminal, then run `star`. The script can take `-Tag v0.1.x` to
install a specific release when the GitHub API is unreachable.

To install by hand instead:

1. Download `star-windows-amd64.zip` from the
   [latest release](https://github.com/GenLabsAI/star/releases/latest).
2. Unzip both `star.exe` and `star-core.exe` into `%USERPROFILE%\bin`.
3. Add `%USERPROFILE%\bin` to your user PATH, then open a new terminal.

Without the PATH entry, `star` is not found by name; run it with its full path
`%USERPROFILE%\bin\star.exe`.

## macOS and Linux

The recommended way is [`install.sh`](../install.sh). It resolves the latest
release, verifies the SHA-256 checksum, unpacks `star` and `star-core` into
`~/bin`, and writes the core to `~/bin/versions/<tag>/star-core`:

```sh
curl -fsSL https://raw.githubusercontent.com/GenLabsAI/star/main/install.sh | sh
```

Pass `--tag v0.1.x` to install a specific release, or `--skip-upgrade` to stop
if `star` is already installed.

To install by hand, download the archive for your system from the
[latest release](https://github.com/GenLabsAI/star/releases/latest):

- macOS amd64: `star-darwin-amd64.tar.gz`
- macOS arm64: `star-darwin-arm64.tar.gz`
- Linux amd64: `star-linux-amd64.tar.gz`
- Linux arm64: `star-linux-arm64.tar.gz`

Unpack `star` and `star-core` into `~/bin` (or any folder on your PATH):

```sh
mkdir -p ~/bin
tar -xzf star-linux-amd64.tar.gz
cp star-linux-amd64/star star-linux-amd64/star-core ~/bin/
chmod +x ~/bin/star ~/bin/star-core
export PATH="$HOME/bin:$PATH"
```

Verify the archive against `checksums.txt` first:

```sh
# Linux
grep "star-linux-amd64.tar.gz" checksums.txt
sha256sum star-linux-amd64.tar.gz

# macOS
grep "star-darwin-arm64.tar.gz" checksums.txt
shasum -a 256 star-darwin-arm64.tar.gz
```

## What happens on first run

- The launcher starts the core beside it (`star-core.exe` / `star-core`), or
  the versioned core in `%USERPROFILE%\bin\versions` (or `~/bin/versions`)
  when you downloaded the core on an earlier run.
- On an interactive start, it also checks GitHub for a newer core and installs
  it into `versions/<tag>` without touching a running session.
- The TUI starts. On first launch with no usable provider, the model picker
  opens so you can choose a provider and sign in.
- In the background it wires Star into Star Desktop's config and tries to
  install or update Star Desktop. Releases up to `v0.1.253` have no Star
  Desktop installer yet, so it prints one line saying so after the TUI exits
  until the next release. Details are in `%USERPROFILE%\bin\desktop.log` (or
  `~/bin/desktop.log`). To install a hand-built Star Desktop installer, set
  `STAR_DESKTOP_INSTALLER` to its path before running `star`; see
  [Star Desktop: start clean on Windows](/star-desktop-clean-install).

## Updating

Every interactive `star` launch checks for a newer core and updates it in the
background, then starts the new version. Turn it off with:

```sh
star --auto-update off
star --auto-update status
star --auto-update on
```

The launcher does not replace itself. When a release includes launcher changes,
download the new `star` / `star.exe` from the release archive.

See the [Getting Started](/getting-started) guide for the first prompt.
