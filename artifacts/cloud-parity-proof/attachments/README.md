# Message attachments on the orb (v0.1.185)

A file attached to a cloud message now reaches the orb's filesystem, so an
agent can open formats it cannot read natively — or write a reader for them.

## What the released client sends

The released TUI (`v0.1.185`, tarball sha256 `d02c571e…c57b0`, `star-core`
sha256 `5f99bbb3…612c`) ran a cloud turn against a local recording relay that
plays the Agent Jobs API and the orb side. In cloud mode the picker is titled
**Add File** and lists every type; selecting `report.pdf` (211 bytes, sha256
`5bfa164f7…7ccf`) and sending *“Read the attached PDF and report what it
says.”* produced this inside `session/prompt`:

```json
{"type":"resource",
 "resource":{"uri":"file:///attachments/report.pdf",
             "mimeType":"application/pdf","blob":"JVBERi0xLjcK…"},
 "_meta":{"attachment":true,"fileName":"report.pdf"}}
```

An image or an audio file still travels as its native block, and every block
carries `_meta.fileName` so the orb knows what to call the file.

## What the orb does with it

`materialize.py` hands that exact captured prompt to the launcher that ships
in `GenLabsAI/opencode-action-harness` — `acp_launch.py`, commit `4fa7e33`,
sha256 `d01ed6ae8a08a074f44a09c3a2be824abebda51e202ea652143a614590c01c60` (see `captures/release-provenance.txt`). The launcher writes the
block into `attachments/` and replaces it with a text note:

```
Attached file "report.pdf"
  path: /…/attachments/report.pdf
  type: application/pdf, 211 bytes
  It is on disk. Read it with your tools. If this environment cannot parse
  the format, write a small reader (a script in any installed language) and
  use it, then report what the file contained. …
```

The file on disk is byte-identical to the one attached (`5bfa164f7…7ccf`),
and the prompt the agent reads carries one note per file. Images stay native
blocks as well, so the model still sees them.

## Why follow-ups work

The hook runs per `session/prompt` frame, not once per environment: every
message is inspected, its attachments written, and its prompt rewritten. A
repeated file name becomes `name-2.ext` instead of overwriting the first, and
re-decoding the same frame is a no-op.

## Limits

2 MiB per file and 2.5 MiB per message (base64 is ~4/3 of the bytes, and a
prompt is a single websocket frame). A file over the limit is named in the
prompt with its size instead of being silently dropped.

## Files

- `captures/tui.txt` — the released TUI with the attachment chip and reply.
- `captures/prompt-blocks.json` — the exact prompt blocks the relay recorded.
- `captures/prompt-frame.json` — the relay's recorded `session_prompt` event.
- `captures/materialize.txt` — launcher output, rewritten prompt, sha256.
- `captures/release-provenance.txt` — tag, commits, artifact hashes.
- `materialize.py` — the offline half: captured frame → files on disk.

## What this does not prove

The sealed bridge on a live orb was not exercised: that needs a GenLabs
sign-in and a real orb (blocker 1 in `docs/orbs.md`). The launcher's hook is
proven against the exact frames the released client sends and against a
stand-in bridge (`test_acp_launch.py` in the harness repo), and the workflow
falls back to running the bridge directly if the launcher is missing.
