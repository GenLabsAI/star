# Star is out (January 1, v0.1.255)

Star is an agent that lives in your terminal. You type what you want, it reads your repo, edits files, runs commands, and tells you what it did. It is a fork of Crush by Charm.

It also comes with Star Desktop, a desktop app for the same agent, and Star Web, a browser view of your threads. The Star Web address is [STAR WEB LINK] (ccocks has not yet chosen where the new Star Web page lives).

What you can do on day one:

- Run `star` in any project folder with the model of your choice.
- Watch, open, or read your cloud and local threads in Star Web.
- See what is running on this machine and in the cloud in Watchtower.
- Sign in once with `star login`. Your threads follow your account. Sign in to Star Web at [STAR WEB LINK].

Install:

- **Windows:** run `star-install.ps1` from the repo, or unzip `star-windows-amd64.zip` into `%USERPROFILE%\bin`. See [RELEASE LINK].
- **macOS:** run the install script with `curl -fsSL https://raw.githubusercontent.com/GenLabsAI/star/main/install.sh | sh`, or take `star-darwin-arm64.tar.gz` (Apple Silicon) or `star-darwin-amd64.tar.gz` (Intel). See [RELEASE LINK].
- **Linux:** same install script, or `star-linux-amd64.tar.gz` / `star-linux-arm64.tar.gz`. See [RELEASE LINK].

Star Desktop installers for Linux are in the same release. macOS and Windows desktop installers are not built yet.

First run opens a model picker. Pick a provider, sign in, and go.

Read [known-issues.md](known-issues.md) before you install. It is short and honest.

## Short version (social)

Star is a coding agent in your terminal, with a desktop app and a browser view. Install it on Windows, macOS, or Linux from [RELEASE LINK] and run `star`.
