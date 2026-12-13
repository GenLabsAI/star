**Star Desktop now has a terminal on the cloud machine. Pictures below.**

I built it, ran it against the real cloud, and took these pictures while I used it. Nothing is merged; `main` is untouched.

### What you do

In the app, open a workspace, press the plus next to the tabs, and pick **Star cloud machine**. A terminal opens. It takes about a minute for the cloud machine to start, and the pane says so. Then you type.

### The pictures

**1. The terminal is in the app's terminal list.**

![Star cloud machine in the terminal list](https://raw.githubusercontent.com/GenLabsAI/star/0f6a16a6db044a848d0fdb704eb8965a482a4803/artifacts/cloud-terminal-desktop/shots/01-workspace.png)

**2. Opened. The tab is named "Star cloud machine", and the pane says where the commands run.**

![The cloud terminal opening](https://raw.githubusercontent.com/GenLabsAI/star/0f6a16a6db044a848d0fdb704eb8965a482a4803/artifacts/cloud-terminal-desktop/shots/09-new-tab.png)

**3. Typed commands, real answers.**

`hostname` gives `runnervm5g69j`, `pwd` gives `/home/runner`, `uname -sr` gives `Linux 7.0.0-1020-azure`, `whoami` gives `runner`.

![Commands and their answers](https://raw.githubusercontent.com/GenLabsAI/star/0f6a16a6db044a848d0fdb704eb8965a482a4803/artifacts/cloud-terminal-desktop/shots/10-cloud-commands.png)

**4. Proof it is not the laptop.**

`actions=true runner=GitHub Actions 1000008420`, `/etc/hostname` is `runnervm5g69j`, `/home/runner` holds `actions-runner harness work`, and `stty size` says `49 99`.

![Proof the shell is on the cloud machine](https://raw.githubusercontent.com/GenLabsAI/star/0f6a16a6db044a848d0fdb704eb8965a482a4803/artifacts/cloud-terminal-desktop/shots/12-cloud-proof.png)

**5. The same app, a normal terminal, for comparison.**

Same app, same window: the laptop is `k2dusdo699`, the folder is `/workspace/chats/...`, the kernel is `Linux 7.0.0-38-generic`. Different machine, different kernel, different folder.

![A normal terminal in the same app](https://raw.githubusercontent.com/GenLabsAI/star/0f6a16a6db044a848d0fdb704eb8965a482a4803/artifacts/cloud-terminal-desktop/shots/07-local-terminal.png)

**6. Resizing works.**

I made the window narrower and ran `stty size` again: `49 99` became `49 103`.

![The shell follows the window size](https://raw.githubusercontent.com/GenLabsAI/star/0f6a16a6db044a848d0fdb704eb8965a482a4803/artifacts/cloud-terminal-desktop/shots/13-resize.png)

### What works

- The terminal opens from the app, is named Star cloud machine, and starts a real shell on the cloud machine.
- Typing works and the answers come back. `hostname`, `pwd`, `uname`, `whoami` and the runner's own environment all answer for the cloud.
- Resizing the window resizes the shell.
- The app writes the terminal entry into its own settings on every launch, so there is nothing to set up.
- One fix was needed: the cloud sends its output compressed, and Star dropped the connection on the first frame until it asked for that. It works now.

### What does not work, or is not proven

- **These are the app's own client in a browser, not the desktop window.** This Linux machine has no screen, and I cannot install the desktop app's system libraries without an admin. It is the same app, the same background service and the same terminal; only the window is different.
- **The shell starts in `/home/runner`, not the folder the agent works in.** A machine that only hosts a terminal has no `/agent/workspace`, so the shared folder is not there. It is the same cloud and the same kind of machine, but not the exact container of the agent's run.
- **The chat still runs on the machine the app runs on.** Only the terminal is on the cloud.
- **Not tested:** what happens when the connection drops and comes back, two people in the same terminal, and closing the tab while a command runs.

### Where it is

Branch `freebuff/1834a6eb41fd9f86ddcf40c4`, commit `0f6a16a6d`. The pictures and the scripts that made them are in `artifacts/cloud-terminal-desktop/`. Nothing is merged and `main` is untouched.
