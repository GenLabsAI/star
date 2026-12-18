#!/usr/bin/env bash
#
# Rebuild the search proof from nothing: seed a demo archive through Star's own
# services, record what the real binary writes, then paint the stills and the
# typing GIF. Nothing here is mocked except the model endpoint the TUI talks to,
# and the search never touches it.
#
# Needs: go, python3 with pyte and Pillow, and JetBrains Mono in .prooftools/fonts
# (or set PROOF_FONTS to the directory that holds JetBrainsMono-*.ttf).
#
#   ./artifacts/session-search-proof/record.sh
#
# Everything lands in artifacts/session-search-proof/frames/.

set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
DEMO=${DEMO:-/tmp/star-search-proof}
OUT=$ROOT/artifacts/session-search-proof/frames
CASTS=$DEMO/casts
STAR=$DEMO/bin/star
HOME_DIR=$DEMO/home
STAR_PROJECT=$DEMO/star
ACME_PROJECT=$DEMO/acme

echo "== building Star"
mkdir -p "$DEMO/bin" "$CASTS" "$OUT" "$HOME_DIR/.config/crush" "$HOME_DIR/.local/share/crush"
(cd "$ROOT" && go build -o "$STAR" ./main.go)

echo "== seeding a demo archive (through the real services)"
rm -rf "$STAR_PROJECT" "$ACME_PROJECT"
mkdir -p "$STAR_PROJECT" "$ACME_PROJECT"
(cd "$ROOT" && go run ./tools/searchproof -data "$STAR_PROJECT/.crush" -project star)
(cd "$ROOT" && go run ./tools/searchproof -data "$ACME_PROJECT/.crush" -project acme)

echo "== writing the demo home"
cat >"$HOME_DIR/.local/share/crush/projects.json" <<JSON
{
  "projects": [
    {"path": "$STAR_PROJECT", "data_dir": "$STAR_PROJECT/.crush", "last_accessed": "2026-12-13T23:00:00Z"},
    {"path": "$ACME_PROJECT", "data_dir": "$ACME_PROJECT/.crush", "last_accessed": "2026-12-12T09:00:00Z"}
  ]
}
JSON
# The TUI needs a model to open a project; the endpoint is a scripted local
# one and the search path never calls it.
cat >"$STAR_PROJECT/crush.json" <<'JSON'
{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": "http://127.0.0.1:8977/v1", "api_key": "test",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 200000, "default_max_tokens": 4096}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}
JSON

export TERM=xterm-256color

echo "== recording the command"
python3 "$ROOT/artifacts/session-search-proof/cast.py" cli "$STAR" "$STAR_PROJECT" "$HOME_DIR" "$STAR_PROJECT/.crush" "" "$CASTS/cli-empty.cast"
python3 "$ROOT/artifacts/session-search-proof/cast.py" cli "$STAR" "$STAR_PROJECT" "$HOME_DIR" "$STAR_PROJECT/.crush" "migration happy path" "$CASTS/cli-strong.cast"
python3 "$ROOT/artifacts/session-search-proof/cast.py" cli "$STAR" "$STAR_PROJECT" "$HOME_DIR" "$STAR_PROJECT/.crush" "kubernetes helm chart" "$CASTS/cli-none.cast"

echo "== recording the TUI dialog"
python3 "$ROOT/artifacts/session-search-proof/cast.py" tui "$STAR" "$STAR_PROJECT" "$HOME_DIR" "$CASTS/tui.cast"

echo "== painting"
for cast in cli-empty cli-strong cli-none tui; do
  python3 "$ROOT/artifacts/session-search-proof/render.py" stills "$CASTS/$cast.cast" "$OUT" | grep -v MISSING || true
done
python3 "$ROOT/artifacts/session-search-proof/render.py" gif "$CASTS/tui.cast" "$OUT/narrowing.gif" \
  --crop 8,1,122,26 --scale 0.8

echo "== done"
ls -1 "$OUT"
