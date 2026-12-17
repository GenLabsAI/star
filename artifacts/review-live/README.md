# `/review` live pane: proof run

Branch: `feat/review-pane`

This is a real `star-core` TUI run against a purpose-built Go repository with
real tests and four uncommitted defects. The binary was built from this branch.
The model was `deca-2.6-mini` through an OpenAI-compatible provider. The review
agent ran in its own read-only child session.

## What the run shows

| Frame | What it proves |
| --- | --- |
| `02-reviewing.png` | `/review` opens the Code Review pane with `Reviewing code...` and `Still reviewing...`. |
| `03-live-still-01.png` | The first finding appears while the review is still running. |
| `03-live-still-02.png` | A second finding streams in; `Still reviewing...` is still under the rows. |
| `03-live-still-03.png` | A third finding streams in; `Still reviewing...` remains. |
| `04-done.png` | The agent sent its done signal. The review stopped, all four rows are present, and the pane says `Review complete. Select findings to fix.` with `Fix Selected (0)` and `Fix All`. |
| `05-selected.png` | Space toggles real checkboxes. Two rows are `[x]`; the button says `Fix Selected (2)`. |
| `06-fix-prompt.png` | Enter sends only the two checked findings to the coder. The user turn says `Fix only these 2 code review findings. Leave every other problem in the tree alone.` |
| `07-after-fix.png` | The coder edits only `catalog/service.go` and `paging/paging.go`. |
| `08-security-review.png` | `/security-review` uses the same live pane and still works. |

`review-live.gif` plays the frames in order.

## The repository and the defects

The fixture is at `/tmp/star-review-proof/repo`, module `example.com/shop`, with
four packages and tests. The baseline commit is
`43daa7ff452b81dae445e6253d99b08e7249eaa2`. Four defects were left
uncommitted:

1. `catalog/service.go`: `Get` returns `(nil, nil)` for a missing item. The
   caller in `httpapi/handler.go` writes `200 null` instead of 404.
2. `httpapi/handler.go`: the download traversal guard is removed.
3. `fileio/config.go`: `Close` errors are swallowed by `defer f.Close()`.
4. `paging/paging.go`: `Window` returns `items[:len(items)-1]`, dropping the
   tail.

The review found all four. It found the caller regression in `httpapi` by
reading the caller, not just the diff. It also found a problem in
`httpapi/handler_test.go` on the security run because the test no longer
enforces traversal rejection.

## Selection and fix result

The run checked the catalog and paging findings and left the httpapi and fileio
findings unchecked. `state.txt` has the hashes:

- `catalog/service.go`: hash changed; the missing-item branch is back to
  `return nil, ErrNotFound`.
- `paging/paging.go`: hash changed; `Window` returns `items`.
- `fileio/config.go`: hash unchanged from the before tree.
- `httpapi/handler.go`: hash unchanged from the before tree.

Targeted tests before the fix:

```
--- FAIL: TestGetMissingReturnsError
    Get(missing) error = <nil>, want ErrNotFound
--- FAIL: TestWindowKeepsEveryItem
    Window = [1 2], want all three items
```

After the fix:

```
ok  example.com/shop/catalog
ok  example.com/shop/paging
```

The full before and after diffs are `before.patch` and `after.patch`. The full
captured terminal session is `review-session.log`.

## What this does not prove

This is a purpose-built repository, not an unrelated open-source project. The
review model is nondeterministic: an earlier run found the same catalog, paging,
and caller problems but missed the traversal guard; the security run above
found the traversal guard and the close problem. The pane and the fix hand-back
are deterministic; the exact finding set is not.

No `main` push, merge, or release was done.
