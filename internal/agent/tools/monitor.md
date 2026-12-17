# monitor

Runs a background command and watches it. The thread shows "Star is monitoring a command" with the command, and you are woken when it exits, with its exit status and output.

Use this tool when the user wants something long-running started and watched, for example "start the dev server and tell me if it crashes". You do not need to poll with `job_output`.

## Usage Notes

- The tool returns immediately with a Monitor ID. The command keeps running.
- The thread shows a "Star is monitoring a command" line with the command and its output. That line is Star's own status, not a message from the user or from you.
- When the command finishes, fails or crashes, Star wakes you with its exit status and recent output as a job report. Report that result to the user.
- The user can keep talking to you while the command runs. Answer their questions normally; the monitor keeps running.
- Use the `job_kill` tool with the Monitor ID to stop the command.
- This is best for open-ended processes: a server, a watcher, `tail -f`.
