# Star landing page copy

> **Note:** The page lives at https://deca.genlabs.dev/star. Star Web is live at the same address. The signed-out landing page is finished and waits for ccocks's check before it goes live. The version and file sizes below are from the v0.1.256 downloads list. Do not round or edit them without re-checking the release.

## Headline

Star: an agent in your terminal, and everywhere else you work.

## Subhead

Star reads your code, edits files, and runs commands from the terminal. Star Desktop and Star Web show the same threads on your machine and in the cloud, from one sign-in.

## Features

- **In your terminal.** Run `star` in any project folder. Pick a model, type what you want, and watch it work. It ships as two files with a fast splash screen and a Go core.
- **On your desktop.** Star Desktop is the same agent in a window, with projects, history search, teams with private and public threads, and Watchtower: one screen that shows every agent you have running, here and in the cloud.
- **In the browser.** Star Web opens your threads from any browser. Sign in with your GenLabs account and read cloud threads, or a local run from another device (read-only there, as it should be).
- **Your account owns your work.** Threads, agents, and memory follow your sign-in, local or cloud. You can also bring your own model provider and run everything on your own machine.

## Download

Current release: **v0.1.256**. Every file below is a direct link to https://github.com/GenLabsAI/star/releases/tag/v0.1.256. Checksums are in `checksums.txt` on the same release. Sizes are in bytes.

### Star terminal app

| Platform | File | Size |
| --- | --- | ---: |
| Linux x86_64 | `star-linux-amd64.tar.gz` | 34,863,515 |
| Linux aarch64 | `star-linux-arm64.tar.gz` | 31,898,414 |
| macOS Apple Silicon | `star-darwin-arm64.tar.gz` | 33,370,791 |
| macOS Intel | `star-darwin-amd64.tar.gz` | 35,402,704 |
| Windows x64 | `star-windows-amd64.zip` | 36,026,183 |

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

### Star Desktop

| Platform | File | Size | Use |
| --- | --- | ---: | --- |
| Linux x64 | `Star-Desktop-x86_64.AppImage` | 185,104,259 | `chmod +x` and run. No install. |
| Linux x64 | `Star-Desktop-0.1.256-amd64.deb` | 151,004,660 | `sudo apt install ./Star-Desktop-0.1.256-amd64.deb` |
| Linux x64 | `Star-Desktop-0.1.256-x86_64.rpm` | 128,502,205 | `sudo dnf install ./Star-Desktop-0.1.256-x86_64.rpm` |
| Linux x64 | `Star-Desktop-0.1.256-x64.tar.gz` | 179,965,299 | Extract and run `Star-Desktop-0.1.256-x64/Star Desktop` |
| macOS Apple Silicon | `Star-Desktop-0.1.256-arm64.dmg` | 205,296,092 | Open the `.dmg` and install the app. |
| macOS Intel | `Star-Desktop-0.1.256-x64.dmg` | 213,053,033 | Same as macOS Apple Silicon. |
| Windows x64 | `Star-Desktop-Setup-0.1.256-x64.exe` | 165,493,493 | Run the installer. |
| Windows arm64 | `Star-Desktop-Setup-0.1.256-arm64.exe` | 159,860,926 | Run the installer. |

Star Desktop is unsigned. Your OS will warn you on first open; allow the app in your security settings. The release also lists `Star-Desktop-Setup-0.1.256.exe` and the update manifests.

### Launchers only

For a machine that already has Star installed and needs the launcher binary replaced:

| File | Size |
| --- | ---: |
| `star-linux-amd64.bin` | 1,743,512 |
| `star-linux-arm64.bin` | 1,512,448 |
| `star-darwin-amd64.bin` | 1,514,936 |
| `star-darwin-arm64.bin` | 1,337,584 |
| `star-windows-amd64.exe` | 1,497,600 |

Sign in at https://deca.genlabs.dev/star, or run `star login` in the terminal.

## FAQ

**Is Star free?**
Star is open source under MIT and runs on your machine with the model provider you choose. A cloud run uses your GenLabs account's models or a model key saved on the account. With your own key, no credits are needed. The cloud sandbox can install common packages.

**Which model providers work?**
Bring your own: Anthropic, OpenAI, Gemini, OpenRouter, Hyper, and others, plus local and custom OpenAI- or Anthropic-compatible endpoints. Keys already in your environment are picked up automatically.

**Do I need an account?**
For the terminal alone, no. For cloud threads, teams, and Star Web, yes: run `star login` or sign in at https://deca.genlabs.dev/star.

**Why does macOS or Windows warn me when I run it?**
Star Desktop builds are unsigned by decision, and the macOS CLI builds are not signed yet. Allow the file in your OS security settings. The checksums are published on the release.

**Where is the desktop app for Mac and Windows?**
It is in the release above, for macOS (Apple Silicon and Intel) and Windows (x64 and arm64). These builds are unsigned, so your OS will warn you on first open. The terminal app works on all three systems.

**Something is broken. Where do I go?**
Read [known-issues.md](known-issues.md) first, then open an issue at [https://github.com/GenLabsAI/star/issues/new](https://github.com/GenLabsAI/star/issues/new) with your `star --version`, OS, and steps. See [support.md](support.md).
