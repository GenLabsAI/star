#!/usr/bin/env bash
# Capture the proof transcript with script(1), then render the replay GIF.
#
#   bash artifacts/handoff-proof/record-proof.sh
#
# The transcript is the authority: real captured output, ANSI stripped. The
# GIF is a replay of that transcript (this sandbox has no screen recorder), and
# is skipped when Pillow is unavailable.
set -uo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
RAW=$(mktemp)
trap 'rm -f "$RAW"' EXIT

echo "capturing: bash $HERE/run-proof.sh"
if ! script -q -e -c "bash '$HERE/run-proof.sh'" "$RAW" >/dev/null; then
	echo "run-proof.sh failed; transcript not written" >&2
	exit 1
fi

python3 - "$RAW" "$HERE/roundtrip-transcript.txt" <<'PY'
import re
import sys

raw_path, out_path = sys.argv[1], sys.argv[2]
raw = open(raw_path, encoding="utf-8", errors="replace").read()
ansi = re.compile(r"\x1B\[[0-9;?]*[a-zA-Z]")
clean = ansi.sub("", raw).replace("\r\n", "\n").replace("\r", "")
lines = [line.rstrip() for line in clean.split("\n")]
lines = [line for line in lines if not line.startswith(("Script started on", "Script done on"))]
while lines and not lines[-1].strip():
    lines.pop()
header = [
    "# handoff bundle proof: transcript",
    "#",
    "# Captured with script(1) from: bash artifacts/handoff-proof/run-proof.sh",
    "# on the sandbox this slice was built in. Everything below is real program",
    "# output; nothing is typed in by hand. Regenerate it with record-proof.sh.",
    "",
]
open(out_path, "w", encoding="utf-8").write("\n".join(header + lines) + "\n")
print(f"transcript: {out_path} ({len(lines)} lines)")
PY

if python3 -c "import PIL" 2>/dev/null; then
	python3 "$HERE/render_transcript.py" "$HERE/roundtrip-transcript.txt" "$HERE/proof.gif"
else
	echo "Pillow is not installed; skipping the GIF (the transcript is complete)"
fi
