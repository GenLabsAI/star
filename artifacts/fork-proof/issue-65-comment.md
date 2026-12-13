## Fork a thread: it exists in the terminal today. I fixed one gap and checked Star Desktop.

**Short answer: yes, you can fork a thread today, in the terminal.** Open the
command list (`/` or `ctrl+p`) and pick **Fork From...**, or click a message
and use the **Fork** button on its top right. Star copies the conversation up
to that message into a new session. The copy gets its own id and the title
`Fork of <original title>`. The original is not touched.

So I did not build a second fork. I fixed one thing it got wrong and checked
the other front end.

### What I fixed

**A fork of a cloud thread used to move to this machine without saying so.**
The new session copied the messages but not the cloud setting, so its prompts
ran locally. Now the fork keeps the setting of the thread it came from, and
the message at the bottom says where it will run.

| Thread you fork | Where the fork runs | What Star says |
| --- | --- | --- |
| Cloud | Cloud | `Forked conversation — the fork runs on the cloud like the original.` |
| Local | This machine | `Forked conversation` |

If the two sides cannot match, the fork runs locally and says only
`Forked conversation`. It never says it is on the cloud when it is not. That
happens in Star Desktop, which has no cloud switch, and in a terminal that
is only a client of a Star server, where cloud turns are not available. The
first prompt in a cloud fork starts a new cloud session for the fork, just
like a normal cloud turn.

### Star Desktop

Star Desktop is the Paseo app with our patches. Paseo v0.20.2 already has a
**Fork** item on an assistant turn. It is on by default (a switch called
`agentForkContext`) and it does not skip agents that speak the desktop's own
protocol (ACP, the Agent Client Protocol), so Star has it too. It opens a new
Star session with a copy of the chat attached, and the source session keeps
running.

That is the app's fork, and it is not the same as Star's fork:

- it copies a shortened text version of the chat, not the exact messages:
  tool calls are summarized;
- the new session gets a generated title of its own, not `Fork of ...`;
- the copy is made by the app, not by Star.

A true fork from the desktop needs one call that does not exist yet: the
`session/fork` method of that protocol. The Go library this repo uses for
the protocol (`acp-go-sdk v0.6.3`) has no fork method, and the Paseo service
behind the app has no fork call of its own to use instead. I stopped there
instead of faking it.

**What I need from you:** say yes or no to adding `session/fork` to Star's
ACP agent and patching the desktop to call it from its Fork menu. That is a
separate change, and I can do it next.

### How long it takes

The fork copies the messages in one database step. Measured here:

| Messages in the thread | Time to fork |
| --- | --- |
| 200 | 23 ms |
| 1,000 | 129 ms |
| 4,000 | 434 ms |

A long thread forks in well under a second.

### Proof

These frames come from the real Star binary, running in a 170x45 terminal.
The model behind it is a small scripted local endpoint: this machine has no
provider keys. Everything above the model is the real app — the fork
command, the message copy, the session store, the cloud setting, the session
list and the screen.

1. **The original thread** — one question, one answer (approach A).

   ![original thread](https://raw.githubusercontent.com/GenLabsAI/star/proof/issue-65-fork-thread/artifacts/fork-proof/frames/01-original-approach-a.png)

2. **The fork keeps the same context.** The title is `Fork of Checkout
   retries`, the same question and answer are there, and the message says
   `Forked conversation`.

   ![fork with the same context](https://raw.githubusercontent.com/GenLabsAI/star/proof/issue-65-fork-thread/artifacts/fork-proof/frames/02-fork-with-the-same-context.png)

3. **A different direction in the fork.** It was asked for approach B and
   answered with approach B, below the copied turn.

   ![fork takes approach B](https://raw.githubusercontent.com/GenLabsAI/star/proof/issue-65-fork-thread/artifacts/fork-proof/frames/03-fork-approach-b.png)

4. **Both are listed side by side** in the session list.

   ![both sessions listed](https://raw.githubusercontent.com/GenLabsAI/star/proof/issue-65-fork-thread/artifacts/fork-proof/frames/04-both-sessions-listed.png)

5. **The original still works.** It kept its own turns, took a new prompt,
   and answered on approach A. Nothing from the fork is in it.

   ![original still works](https://raw.githubusercontent.com/GenLabsAI/star/proof/issue-65-fork-thread/artifacts/fork-proof/frames/05-original-still-works.png)

6. **A cloud fork stays on the cloud.** The message says where it runs...

   ![cloud fork says cloud](https://raw.githubusercontent.com/GenLabsAI/star/proof/issue-65-fork-thread/artifacts/fork-proof/frames/06-cloud-fork-says-cloud.png)

7. **...and the CLOUD badge is still there** once the fork has loaded, with
   the earlier turn copied.

   ![cloud fork keeps the badge](https://raw.githubusercontent.com/GenLabsAI/star/proof/issue-65-fork-thread/artifacts/fork-proof/frames/07-cloud-fork-keeps-the-badge.png)

The recording also logs every model request. The fork's request carried the
earlier question **and** its answer (`carried_question: true`,
`carried_answer_a: true`), so the context was really sent to the model and
not only drawn on the screen.

The frames, the recording and the scripts are on the
`proof/issue-65-fork-thread` branch under `artifacts/fork-proof/`.

### Checks

- `go build ./...` passes.
- `go test ./... -p 2`: no new failures. `internal/config` fails on
  `TestPluginCatalogFailureWhileSignedInAllowsStart` and
  `TestDeclaredOAuthProviderPlugin`, and both fail the same way on a clean
  `origin/main` checkout, so they are not from this change.
  `TestWritePaseoProviderKeepsAWorkingAbsoluteEntry` passed here.
- New test: `TestForkKeepsTheSourceMode`.
- Nothing ran against a real cloud machine: this machine has no cloud
  credentials. The cloud frames show the setting, the badge and the message,
  not a cloud turn.

Branch: `feat/fork-thread`, commit `c2ca54549`.
