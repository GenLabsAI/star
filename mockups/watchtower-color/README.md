# Watchtower colour mockups

Full-colour, high-fidelity mockups of the whole Watchtower experience for
GenLabsAI/star issue #48, plus a short walkthrough video.

The screens use the real text, states and live behaviour from PR #99
(`feat/watchtower-cloud-live`): the canvas of local and cloud cards, the cloud
card detail, the live hub thread with streaming and replay, the inline pending
question, the queued prompt while busy, cancel with attribution, the quiet
empty state, and a narrow-window stack.

## Open it

- `index.html` — gallery with the video and every screen.
- `record.html` — auto-playing HTML walkthrough of all 8 screens.
- `screens/*.png` — individual screenshots (1440×900, and 480×900 for narrow).
- `walkthrough.mp4` — 32-second walkthrough video (1440×810, 30 fps).

## Design tokens

- Background: `#0A0A11`, panels `#101018`, lines `#23232F`
- Star gold accent: `#F5A623`
- Running `#5CC8FF`, waiting `#F5A623`, done / live `#3DDC97`,
  failed `#FF5C7A`, stopped `#8A8FA3`, selection ring `#9B8CFF`
- Fonts: Inter for titles and prose, JetBrains Mono for the terminal UI
  (bundled in `fonts/`)

## Rebuild

The screens live in `screens.js` and use `watchtower.css`. To re-shoot the
PNGs, serve this folder and run `shot.js` with Playwright:

```sh
python3 -m http.server 8123
node shot.js
```

The walkthrough video is made from the PNGs by `make_video.py` (Pillow +
imageio-ffmpeg). It is a design artifact only: no Go or TUI code is changed.
