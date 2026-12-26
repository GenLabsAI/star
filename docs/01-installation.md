---
title: Installation
summary: Install Star on Windows, macOS, and Linux from a GitHub release.
description: Install Star from the published Windows, macOS, and Linux release archives, verify checksums, and place the binaries where the launcher expects them.
tags: Installation, Windows, macOS, Linux, Releases
---

# Install Star

Star is a two-binary product: the `star` launcher and the `star-core` Go
core. Get both from the
[latest release](https://github.com/GenLabsAI/star/releases/latest).

| Platform | Archive | Binaries inside |
| -------- | ------- | --------------- |
| Windows | `star-windows-amd64.zip` | `star.exe`, `star-core.exe` |
| Linux amd64 / arm64 | `star-linux-amd64.tar.gz`, `star-linux-arm64.tar.gz` | `star`, `star-core` |
| macOS amd64 / arm64 | `star-darwin-amd64.tar.gz`, `star-darwin-arm64.tar.gz` | `star`, `star-core` |

Each release also publishes `checksums.txt`.

## Windows

Run the install script in PowerShell. It downloads the latest release, checks
it against `checksums.txt`, installs both binaries into
`%USERPROFILE%\bin`, and adds that folder to your user PATH.

```powershell
Invoke-WebRequest https://raw.githubusercontent.com/GenLabsAI/star/main/star-install.ps1 -OutFile star-install.ps1
.\star-install.ps1
```

Open a new terminal, then run `star`.

To install a specific release, pass `-Tag`:

```powershell
.\star-install.ps1 -Tag v0.1.253
```

## macOS and Linux

```sh
mkdir -p ~/bin
# Replace the asset name with the archive for your platform.
tar -xzf star-linux-amd64.tar.gz
cp star-linux-amd64/star star-linux-amd64/star-core ~/bin/
chmod +x ~/bin/star ~/bin/star-core
~/bin/star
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

## Updating

Every launch checks for a newer release and installs the new core under
`~/bin/versions`. See the main README for how to turn auto-update off. The
launcher does not replace itself; when a release includes launcher changes,
download the new `star` / `star.exe` from the release archive.

## Star Desktop

The same release feed carries Star Desktop installers on Windows, macOS and
Linux. Releases up to `v0.1.253` predate those assets; the first release after
this documentation update includes them.
