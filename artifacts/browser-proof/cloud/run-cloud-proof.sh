#!/usr/bin/env bash
# Record Star's TUI driving a real Deca cloud turn: the cloud agent opens a
# browser on the runner, takes a screenshot there, and the picture comes back
# into the transcript on this machine as a collapsed image block. The keys
# are then pressed in the recording: o opens the full file, space expands.
#
#   STAR_CORE=/path/to/star-core DECA_API_KEY=... ./run-cloud-proof.sh
#
# Needs: python3 with pyte and Pillow, and go on PATH to build star-core.
#
# The environment is deliberately credential-free: the runner does not
# announce readiness when the ACP init carries a git credential, and Star
# sends one whenever the machine has it. A clean HOME plus an empty global
# git config means discovery finds nothing, which is the known-good shape.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$HERE/../../.." && pwd)"
WORK="${WORK:-/tmp/star-cloud-proof}"
MODEL="${MODEL:-deca-2.5-mini}"
# 170x50 cells at 10x20 pixels is 1700x1000, the proof canvas.
export COLS="${COLS:-170}" ROWS="${ROWS:-50}"
PYTHON="${PYTHON:-python3}"

: "${DECA_API_KEY:?DECA_API_KEY is required}"

mkdir -p "$WORK/conf" "$WORK/data" "$WORK/home" "$WORK/work" "$WORK/out"
: >"$WORK/home/.gitconfig"

if [[ -z "${STAR_CORE:-}" ]]; then
  STAR_CORE="$WORK/star-core"
  (cd "$REPO" && go build -o "$STAR_CORE" .)
fi

cat >"$WORK/conf/crush.json" <<JSON
{
  "providers": {
    "deca": {
      "name": "Deca",
      "type": "openai",
      "base_url": "https://api.genlabs.dev/deca/v1",
      "api_key": "\$DECA_API_KEY",
      "models": [{
        "id": "$MODEL",
        "name": "$MODEL",
        "context_window": 128000,
        "default_max_tokens": 8192
      }]
    }
  },
  "models": {
    "large": {"provider": "deca", "model": "$MODEL"},
    "small": {"provider": "deca", "model": "$MODEL"}
  },
  "permissions": {"allowed_tools": ["browser", "view", "ls", "glob", "grep", "bash"]},
  "options": {
    "disable_default_providers": true,
    "disable_metrics": true,
    "disable_provider_auto_update": true,
    "data_directory": "$WORK/data"
  }
}
JSON

cd "$WORK/work"
env -u GITHUB_TOKEN -u GH_TOKEN -u GIT_ASKPASS -u DECA_GIT_TOKEN \
    HOME="$WORK/home" \
    GIT_CONFIG_GLOBAL="$WORK/home/.gitconfig" \
    GIT_TERMINAL_PROMPT=0 \
    CRUSH_GLOBAL_CONFIG="$WORK/conf" \
    CRUSH_GLOBAL_DATA="$WORK/data" \
    CRUSH_DB="$WORK/data/crush.db" \
    DECA_API_KEY="$DECA_API_KEY" \
    "$PYTHON" "$HERE/record-cloud.py" "$WORK/proof.cast" "$STAR_CORE"

# Stills: end of turn (collapsed), after o, after space (expanded).
"$PYTHON" - "$WORK/proof-moments.json" "$WORK/at.txt" <<'PY'
import json, sys
m = json.load(open(sys.argv[1]))
finished = m["finished_at"]
open_at = m.get("open_at") or finished
expand = m.get("expand_at") or open_at
at = [finished + 1.5, open_at + 2.0, expand + 3.0]
open(sys.argv[2], "w").write(",".join(f"{t:.2f}" for t in at))
PY

FONT="${FONT:-$REPO/artifacts/JetBrainsMono-Regular.ttf}"
if [[ ! -f "$FONT" ]]; then
  FONT="$(cd "$REPO/artifacts" && "$PYTHON" -c 'from tui_font import resolve_font; print(resolve_font())')"
fi

"$PYTHON" "$HERE/render-cast.py" "$WORK/proof.cast" --out "$WORK/out" \
  --font "$FONT" --cell 10x20 --at "$(cat "$WORK/at.txt")"

"$PYTHON" - "$WORK/out" "$WORK/proof-moments.json" <<'PY'
import glob, json, os, sys
from PIL import Image
out, moments = sys.argv[1], json.load(open(sys.argv[2]))
at = [float(v) for v in open(os.path.join(out, "..", "at.txt")).read().split(",")]
names = ["01-cloud-screenshot-collapsed", "02-image-opened", "03-image-expanded"]
for t, name in zip(at, names):
    src = glob.glob(os.path.join(out, f"frame-{t:08.2f}.png"))
    if src:
        Image.open(src[0]).save(os.path.join(out, name + ".png"))
print("stills written")
PY

echo "cast: $WORK/proof.cast"
echo "moments: $WORK/proof-moments.json"
echo "frames: $WORK/out"
