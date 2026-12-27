# Watchtower polish proof (issue #48)

These frames come from the real built Star core app (`go build -o /tmp/star-polish .`)
running in a pseudo-terminal at 140x45, opened fresh against a local stand-in for
the account API (`scripts/fake_account.py`). No production API was called.

## What was run

- `scripts/fake_account.py`: 12 old sessions (2 waiting, 2 running, 4 done,
  2 failed, 2 stopped) served through the same thread, run, event and state
  routes Watchtower reads, plus one control route that adds a new finished
  session after the first look.
- `scripts/drive.py /tmp/star-polish`: opens `/watchtower` in a new home with
  an empty data folder, captures the first look, pans one big canvas with the
  existing `L`/`J` keys, then adds one new finished run and captures it.
- `python3 artifacts/render_tui.py --pattern 'tui-watchtower-polish*.json'
  artifacts/watchtower-polish/grids/ --out artifacts/watchtower-polish/`
  renders the captured cells to PNG.

## Frames

- `tui-watchtower-polish-01-fresh-open.png`: first-ever look. All 12 old
  sessions are on the canvas and none say `unread`. The saved seen baseline has
  12 entries (`logs/watchtower-seen-after-first-look.json`). The header says
  `4 done`, not `4 to read`.
- `tui-watchtower-polish-02-single-canvas.png`: the same one canvas panned
  over many cards. The footer has no `canvas 1/4` or page tabs.
- `tui-watchtower-polish-03-new-unread.png`: after one new finished run arrives,
  only `Fresh cloud proof` says `unread`; the old sessions stay read.

`logs/result.json` records the checks: `fresh_unread_count` 0,
`fresh_has_page_numbers` false, `seen_entries` 12,
`panned_has_canvas_label` false, `after_new_unread_count` 1.
