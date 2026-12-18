# Watchtower TUI mockups (issue #48)

These are mockups of the Watchtower screen in Star. They are made to look like Star does in a terminal, because they are drawn by the real Watchtower screen code (`bubbletea` + `lipgloss`) with true colour, in a plain terminal grid. No browser frame. No web page. No fake window.

The data is the shape the account returns. The layout, borders, colours, status rows, key hints and words come from the Watchtower screen on branch `feat/watchtower-cloud-live`. Screens are at 140x45 characters, except the narrow one at 80x32.

## Walkthrough video

Short video of the screens in order. It is about 33 seconds long and has no sound. The live thread frames show new lines arriving.

- [Walkthrough MP4](walkthrough.mp4)
- [Walkthrough GIF fallback](walkthrough.gif)

![Watchtower walkthrough](walkthrough.gif)

## Screens

### 1. Main Watchtower screen

Local and cloud cards on one canvas: cloud waiting on you, cloud running, cloud done, local running and local failed.

![Main Watchtower screen](01-main-watchtower.png)

### 2. Cloud card detail

Open a cloud card to see its thread, where it runs, the model and the newest result.

![Cloud card detail](02-cloud-card-detail.png)

### 3. Live cloud thread

The live cloud thread with streamed output. New lines from the agent and its tools land as they arrive.

![Live cloud thread](03-live-cloud-thread.png)

### 4. Waiting question with inline answer

A cloud agent is waiting on you. Its question opens in place on the card. Pick a choice or type a note, then press enter.

![Waiting question with inline answer](04-waiting-question.png)

### 5. Queued prompt while the agent is busy

You type a new prompt while the run is active. It waits in line and runs after the active run. The screen shows who sent it.

![Queued prompt while the agent is busy](05-queued-prompt.png)

### 6. Stopped run with who stopped it

You stop the run. The screen says who stopped it and that the cloud runner received the stop.

![Stopped run with who stopped it](06-stopped-run.png)

### 7. Empty state

Nothing is running right now.

![Empty state](07-empty-state.png)

### 8. Narrow terminal width (80 cols)

The same Watchtower canvas in an 80 column terminal.

![Narrow terminal width, 80 cols](08-narrow-80-cols.png)

## Files

- `01-main-watchtower.png` to `08-narrow-80-cols.png` — one PNG per screen.
- `walkthrough.mp4` — the walkthrough video.
- `walkthrough.gif` — animated GIF fallback of the same walkthrough.

Branch: `feat/watchtower-tui-mockups`. No app code was changed. Nothing was merged. Nothing was pushed to `main`.
