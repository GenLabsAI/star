# Watchtower in Star Desktop: mockups

Design mockups for issue #48. These are pictures, not screenshots of the
app. No Go or app code changed.

The screen matches what Watchtower already does in the terminal: one list of
every session on this machine and in the cloud, the helpers inside each
session, state (running, waiting on you, done, failed), time, model, where it
runs, a one-line result for finished sessions, and a way to open any session.
See [PLAN.md](PLAN.md) for the plain-English plan and the open decisions.

## Pictures (1200 x 800)

| File | What it shows |
| --- | --- |
| `watchtower-main-light.png` | Main screen, light mode. Five sessions in different states, helpers, question, results. |
| `watchtower-main-dark.png` | Main screen, dark mode. |
| `watchtower-empty-light.png` | Empty state, light mode. Nothing running or unread. |
| `watchtower-empty-dark.png` | Empty state, dark mode. |
| `watchtower-session-open-light.png` | A waiting cloud session opened from the list into the normal chat view, with the question form. Light mode. |
| `watchtower-session-open-dark.png` | Same screen, dark mode. |
| `watchtower-many-light.png` | Twenty sessions, compact rows with filters. Light mode. |
| `watchtower-many-dark.png` | Same screen, dark mode. |

## Look

- Gold burst mark from Star's own brand (`#F5A623`), the same mark in the
  sidebar and the chat view.
- Same sidebar and layout as the Star Desktop Teams screens.
- State colours: green running, amber waiting on you, red failed, blue done
  and unread. Each state also has a word and a symbol, so colour is not the
  only signal.
- Fonts: Inter for UI text, JetBrains Mono for helper chips.
