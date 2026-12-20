#!/usr/bin/env bash
# Run Star in CI and get the answer as data.
#
# The JSON object goes to stdout, so it is saved to a file. The exit code
# says what happened, and the script passes it on to the CI job.
#
# Usage: ./examples/run-json-ci.sh [answer-file]
set -u

answer_file="${1:-star-answer.json}"
prompt="Review the staged diff and write one line with the verdict."

star run --json --max-turns 8 --max-cost 0.25 "$prompt" > "$answer_file"
code=$?

case "$code" in
  0) echo "ok: the answer is in $answer_file" ;;
  2) echo "refused: Star or a hook denied a tool call" ;;
  3) echo "tool failure: a tool failed and the run gave no answer" ;;
  4) echo "cap hit: the run stopped at a turn or spend cap" ;;
  *) echo "error: star exited with code $code" ;;
esac

# The answer is in the text field. jq is optional.
if command -v jq >/dev/null 2>&1; then
  jq -r '.text' "$answer_file"
fi

exit "$code"
