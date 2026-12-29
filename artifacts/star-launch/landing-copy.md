# Star landing page copy

> **Note:** This page lives at https://deca.genlabs.dev/star. The Star Web address is the same: https://deca.genlabs.dev/star. [RELEASE LINK] is still open. Use the latest GitHub release page if that is where the downloads live. The version and file sizes below are from the v0.1.255 downloads list. Do not round or edit them without re-checking the release.

## Headline

Star: an agent in your terminal, and everywhere else you work.

## Subhead

Star reads your code, edits files, and runs commands from the terminal. Star Desktop and Star Web show the same threads on your machine and in the cloud, from one sign-in.

## Features

- **In your terminal.** Run `star` in any project folder. Pick a model, type what you want, and watch it work. It ships as two files with a fast splash screen and a Go core.
- **On your desktop.** Star Desktop is the same agent in a window, with projects, history search, teams, and Watchtower: one screen that shows every agent you have running, here and in the cloud.
- **In the browser.** Star Web opens your threads from any browser. Sign in with your GenLabs account and read cloud threads, or a local run from another device (read-only there, as it should be).
- **Your account owns your work.** Threads, agents, and memory follow your sign-in, local or cloud. You can also bring your own model provider and run everything on your own machine.

## Download

Current release: **v0.1.255**. Every file below is a direct link to [RELEASE LINK]. Checksums are in `checksums.txt` on the same release. Sizes are in bytes.

### Star terminal app

| Platform | File | Size |
| --- | --- | ---: |
| Linux x86_64 | `star-linux-amd64.tar.gz` | 34,869,742 |
| Linux aarch64 | `star-linux-arm64.tar.gz` | 31,908,764 |
| macOS Apple Silicon | `star-darwin-arm64.tar.gz` | 33,399,678 |
| macOS Intel | `star-darwin-amd64.tar.gz` | 36,400,131 |
| Windows x64 | `star-windows-amd64.zip` | 35,318,652 |

Install in one line:

```sh
# macOS and Linux
curl -fsSL https://raw.githubusercontent.com/GenLabsAI/star/main/install.sh | sh
```

```powershell
# Windows
Invoke-WebRequest "https://raw.githubusercontent.com/GenLabsAI/star/main/star-install.ps1" -OutFile "$env:TEMP\star-install.ps1"
powershell -ExecutionPolicy Bypass -File "$env:TEMP\star-install.ps1"
```

Or unpack the archive by hand into `~/bin` (`%USERPROFILE%\bin` on Windows) and run `star` (`star.exe` on Windows).

### Star Desktop (Linux x64)

| File | Size | Use |
| --- | ---: | --- |
| `Star-Desktop-x86_64.AppImage` | 185,094,749 | `chmod +x` and run. No install. |
| `Star-Desktop-0.1.255-amd64.deb` | 149,985,452 | `sudo apt install ./Star-Desktop-0.1.255-amd64.deb` |
| `Star-Desktop-0.1.255-x86_64.rpm` | 128,502,861 | `sudo dnf install ./Star-Desktop-0.1.255-x86_64.rpm` |
| `Star-Desktop-0.1.255-x64.tar.gz` | 179,952,770 | Extract and run `Star-Desktop-0.1.255-x64/Star Desktop` |
| `latest-linux.yml` | 703 | Update manifest. Do not run by hand. |

macOS and Windows Star Desktop installers are not in this release yet.

### Launchers only

For a machine that already has Star installed and needs the launcher binary replaced:

| File | Size |
| --- | ---: |
| `star-linux-amd64.bin` | 1,748,576 |
| `star-linux-arm64.bin` | 1,523,136 |
| `star-darwin-amd64.bin` | 1,544,320 |
| `star-darwin-arm64.bin` | 1,331,536 |
| `star-windows-amd64.exe` | 1,618,432 |

Sign in at https://deca.genlabs.dev/star, or run `star login` in the terminal.

## FAQ

**Is Star free?**
Star is open source under MIT and runs on your machine with the model provider you choose. Cloud runs use your GenLabs account and its credits; the no-credits message points to your profile page.

**Which model providers work?**
Bring your own: Anthropic, OpenAI, Gemini, OpenRouter, Hyper, and others, plus local and custom OpenAI- or Anthropic-compatible endpoints. Keys already in your environment are picked up automatically.

**Do I need an account?**
For the terminal alone, no. For cloud threads, teams, and Star Web, yes: run `star login` or sign in at https://deca.genlabs.dev/star.

**Why does macOS or Windows warn me when I run it?**
The macOS CLI builds are not signed yet, and the macOS and Windows desktop builds are unsigned by decision. Allow the file in your OS security settings. The checksums are published on the release.

**Where is the desktop app for Mac and Windows?**
Not built yet for this release. Linux Star Desktop files are above. The terminal app works on all three systems. On this release, `star` still wires itself in for you when the installer is available.

**Something is broken. Where do I go?**
Read [known-issues.md](known-issues.md) first, then open an issue at [https://github.com/GenLabsAI/star/issues/new](https://github.com/GenLabsAI/star/issues/new) with your `star --version`, OS, and steps. See [support.md](support.md).
