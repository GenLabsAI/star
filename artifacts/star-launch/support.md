# Getting help

Star is new. If something breaks, tell us and we will look at it.

## Where to ask

- **Bugs and broken installs:** open an issue at [https://github.com/GenLabsAI/star/issues/new](https://github.com/GenLabsAI/star/issues/new). This is the tracked channel and the one that gets fixed.
- **Email:** help@genlabs.dev. Use this address only if you cannot open a GitHub issue, or if the issue contains something private.
- **Security problems:** do not post details in a public issue. Email [SECURITY EMAIL] instead. Still open: ccocks has not chosen a security address yet. Do not invent one.
- **Chat:** [SUPPORT CHAT LINK]. Still open: ccocks has not chosen a chat link yet. Do not invent one. The repo does not name a Star community channel yet. Do not use the upstream Charm Discord for Star problems.

## What to include

A short, complete report gets fixed faster than a long story. Copy this list into your issue:

- **Star version:** run `star --version` and paste the line. It looks like `star version v0.1.256`.
- **Operating system and version:** for example Windows 11, macOS 15 on Apple Silicon, or Ubuntu 24.04 on x86_64.
- **How you installed it:** install script, release archive name, or `star desktop --install`.
- **What you did:** the exact commands or clicks, in order, from opening the terminal or app.
- **What you expected:** one sentence.
- **What happened:** the actual error text or what you saw. Paste text, not only a screenshot.
- **Logs when relevant:** `star logs` for the terminal, and `~/bin/desktop.log` (or `%USERPROFILE%\bin\desktop.log` on Windows) for Star Desktop.
- **Sign-in state:** signed in with `star login`, signed out, or session expired, if the problem is in Star Web, teams, or cloud threads.

Do not paste API keys, tokens, passwords, or full home directory paths you do not want public. Remove them from logs before posting.

## Who checks it

- **ccocks** reads the launch issues and decides what blocks the next release.
- **The Star maintainers** (the people merging into `GenLabsAI/star`) triage new issues, ask for missing details, and fix bugs.
- **Star Desktop and Star Web fixes** go through the same issue tracker, even when the fix lands in the patch series or the website repo.

There is no paid support and no service level at launch. Issues are answered when the maintainers are at the keyboard. If a release breaks something badly, we will post a notice and a rollback note; see [rollback.md](rollback.md).

## Known issues first

Before you file, check [known-issues.md](known-issues.md). If your problem is on that list, you do not need to report it again. A comment with your OS and version is still useful.
