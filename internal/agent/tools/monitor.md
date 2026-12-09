# monitor

Runs a background command and watches it. Star shows the command and its output in a monitor toast, and you are woken once, when it exits, with the result.

Use this tool when the user wants something long-running started and watched, for example "start the dev server and tell me if it crashes". You do not need to poll with `job_output`.

## Usage Notes

- The tool returns immediately with a Monitor ID. The command keeps running.
- While you watch, Star shows the command, how long it has run and its output in a toast. This is not a message in the conversation, from the user or from you.
- New output does not wake you. You are woken once, when the command exits, with its recent output and exit status. Report that result to the user.
- The user can keep talking to you while the command runs. Answer their questions normally; the monitor keeps running.
- Use the `job_kill` tool with the Monitor ID to stop the command.
- This is best for open-ended processes: a server, a watcher, `tail -f`.
