# Session search proof

The pictures and the recording in `frames/` come from the real binary built
from this branch. `record.sh` seeds a demo archive through Star's own message
and search services, records every byte the binary writes to a terminal, and
paints that recording with `render.py`. Nothing is drawn by hand.

## The pictures

| file | what it shows |
| --- | --- |
| `frames/cli-empty-query.png` | `star session search` with no words: what to type, which filters exist |
| `frames/cli-strong-hits.png` | one strong match: session, when, the part that matched, the phrase made visible |
| `frames/cli-no-match.png` | a query with nothing behind it: one plain sentence, no padding |
| `frames/tui-empty-query.png` | the same empty query in the TUI dialog (`ctrl+p`, "search") |
| `frames/tui-strong-hits.png` | "migration": three parts of one session, ranked, labelled |
| `frames/tui-narrowed.png` | the same query with one more word: the list narrows to one row |
| `frames/tui-no-match.png` | a query with nothing behind it, in the dialog |
| `frames/tui-deploy.png` | "deploy": message, answer and command from one session, title and age on each row |
| `frames/narrowing.gif` | typing "migration happy path" and watching the list narrow |

## Rows before and after the spacing fix

The same archive and the same query ("migration") in a real terminal, at 80, 120
and 160 columns. `before-*` is the branch before the fix, `after-*` is now.

| file | what it shows |
| --- | --- |
| `frames/before-80.png`, `frames/after-80.png` | a narrow terminal: the label runs into the snippet and the note wraps onto a second line; after, one clean column grid and the note on one line |
| `frames/before-120.png`, `frames/after-120.png` | a normal terminal: rows touching, the highlight short of the dialog's edge |
| `frames/before-160.png`, `frames/after-160.png` | the wide terminal: the same, the dialog at its maximum width |

The selected row in the `after-*` pictures is two lines tall: the snippet keeps
going under its own column, the title and the age stay on the first line, and
the highlight covers both lines as one band. Every other row is one line. The
columns do not move when the selection moves.

Regenerate one with

```sh
STAR_PROOF_COLS=120 STAR_PROOF_ROWS=40 python3 artifacts/session-search-proof/cast.py \
  tui <star-binary> <project> <home> /tmp/tui.cast
python3 artifacts/session-search-proof/dialog_stills.py /tmp/tui.cast out.png \
  --query migration --require "your message,agent answer"
```

Star Desktop is not in this repository (it patches the Paseo app). Its search
panel was captured from the web UI the daemon serves, in a browser, with a
stubbed desktop bridge; see `desktop/README.md` and `desktop/frames/`. The
desktop half is also covered by `internal/cmd/session_search_desktop_test.go`,
which reads the patch and fails when its TypeScript types drift from the JSON
the command writes.

## Before and after

The same seeded archive, searched with the binary from `main` and with the
binary from this branch.

| query | before | after | why it is better |
| --- | --- | --- | --- |
| `migration happy path` | 1 hit, no part label, only the date, the matched words not visible | 1 hit labelled "your message", the phrase highlighted, "1 hour ago" | you can see why it matched without opening it |
| `deploy` | 4 rows for 1 session: a title row that repeats the session title, three message rows in time order, one command glued to its output | 3 rows: your message, agent answer, command; no repeated title row; best match first | fewer rows, each one says which part it is, and the order is by match |
| `checkout --all` | 0 hits: only the current project was searched | 2 hits from the "acme" project | the session you remember is in another project |
| `migratoin` | 0 hits | 2 hits, ranked, the typo did not matter | a typo does not hide the session |
| `the and of` | 1 hit: a session that happened to contain all three common words | nothing searched, and one line saying every word is common | no noise dressed up as a result |

## What the ranking does

- All words first, then some; an exact phrase wins; the session title counts
  more than a mention.
- A word the user typed counts more than a word deep inside tool output: long
  text is diluted, and a message counts more than a command's output.
- Weak matches are dropped rather than padded: a query of three or more words
  must match at least half of them.
- A typo or a half-typed word still matches, but only through a narrower rule,
  so it never outranks a real word.
- Common words (`the`, `and`, `of`) are not searched. If every word is common,
  the search says so and searches nothing.
- Titles are not repeated: a session shows its title once, and at most a
  quarter of the page.
- Filters are words in the query (`since:week`, `source:cloud`,
  `project:star`), so the command, the dialog and the app all have them.

## Regenerating

```sh
./artifacts/session-search-proof/record.sh
```

It needs `go`, `python3` with `pyte` and `Pillow`, and JetBrains Mono in
`.prooftools/fonts` (`PROOF_FONTS` points somewhere else). The demo archive,
the casts and the binary land in `/tmp/star-search-proof`.

The desktop TypeScript lives in `desktop/`. After editing it, run

```sh
python3 artifacts/session-search-proof/desktop/apply-to-patch.py
```

which copies it into `patches/0023-session-search.patch` and checks every hunk
header.
