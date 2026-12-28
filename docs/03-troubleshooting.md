---
title: Q&A
summary: Fix common Star problems such as Star not being on PATH, clipboard copy and paste, and finding logs.
description: Troubleshoot Star on Windows and other systems, including PATH, clipboard, config and logs.
tags: troubleshooting, clipboard, logs, windows, path, clean
---

## Windows says `star` is not recognized

`star.exe` is not on your PATH. The install script adds `%USERPROFILE%\bin` to
your user PATH, but an already-open terminal keeps its old PATH. Open a new
terminal and run `star` again, or run `%USERPROFILE%\bin\star.exe` directly.
To add the folder yourself:

```powershell
$bin = Join-Path $env:USERPROFILE "bin"
[Environment]::SetEnvironmentVariable("Path", [Environment]::GetEnvironmentVariable("Path", "User").TrimEnd(";") + ";" + $bin, "User")
```

## Star Desktop did not install or start

Existing releases publish `star` and `star-core` only, so there is no Star
Desktop installer to download yet. `star` still wires itself into Star Desktop
and prints one line after the TUI exits saying that the latest release has no
Star Desktop installer. Read `%USERPROFILE%\bin\desktop.log` for details.

To install a hand-built installer, set `STAR_DESKTOP_INSTALLER` to the
installer's path, then run `star`. To remove an old Paseo install and start
clean, follow [Star Desktop: start clean on Windows](/star-desktop-clean-install).

## Why is clipboard copy and paste not working?

Installing an extra tool might be needed on Unix-like environments.

| Environment         | Tool                     |
| ------------------- | ------------------------ |
| Windows             | Native support           |
| macOS               | Native support           |
| Linux/BSD + Wayland | `wl-copy` and `wl-paste` |
| Linux/BSD + X11     | `xclip` or `xsel`        |

## Why can't I select text with my mouse?

Star captures the mouse for clicks and scrolling. To let your terminal or tmux
handle selection and copy/paste instead, turn mouse capture off:

<code-group>

```bash title="crushrc"
# crushrc
option ui mouse false
```

```json title="crush.json"
{
  "options": { "tui": { "mouse": false } }
}
```

</code-group>

## Is my config causing this?

Start Star with `--clean` to rule it out. It ignores all of your config,
plugins, skills, and context files for that run, and keeps nothing afterward.
See [Starting clean](/configuration#starting-clean).

```bash
star --clean
```

## Still stuck?

Logs are your friend: [Logging](/advanced/logging) covers `star logs`,
`--follow`, and `--debug`. Star Desktop setup details are in
`%USERPROFILE%\bin\desktop.log` (or `~/bin/desktop.log`).

Need help? Open an issue at
<https://github.com/GenLabsAI/star/issues>.
