# Star Desktop shows the credit balance

Patch: `patches/0019-desktop-credits.patch` (applies after `0001`-`0018`).

Star Desktop now shows how many GenLabs credits the signed-in account has left,
from the same account number the terminal shows. The figure is read on the
machine, through the Star CLI, so the app never talks to the account API itself
and never holds a key.

## Where it shows

A single line at the bottom of the left sidebar, above the Usage and plugin
rows:

```
4,750 credits left
```

or, when the balance cannot be read, one short line with the reason:

```
Credits unknown · not signed in (run `star login`, or set DECA_API_KEY)
```

The line draws nothing in the web UI, which has no Star CLI to ask.

## How it reads the number

1. The renderer calls `readStarCredits()` through the desktop preload bridge.
2. Electron main (`packages/desktop/src/features/star-credits.ts`) runs
   `star credits --json` and parses one JSON line.
3. `star credits --json` prints `{"credits":4750,"known":true}` when the
   account API answers, or `{"known":false,"reason":"..."}` when it does not.

`known` must be `true` and `credits` must be a finite number before any figure
is drawn. The number is formatted with thousands separators and every decimal
it carries: nothing is rounded, because this is money.

The balance is read when the app starts and once more when the window comes
back to the front, since a Star run in a terminal can spend credits while the
app is in the background. There is no polling timer.

## Files

| File | Change |
| ---- | ------ |
| `packages/desktop/src/features/star-credits.ts` | New: runs `star credits --json`, parses the one JSON line |
| `packages/desktop/src/features/star-cloud.ts` | The `starBinary()` lookup is exported so both features find the same CLI |
| `packages/desktop/src/main.ts` | `paseo:star-credits` IPC handler |
| `packages/desktop/src/preload.ts` | `readStarCredits` on the bridge |
| `packages/app/src/desktop/host.ts` | `StarCredits` type and the optional bridge method |
| `packages/app/src/hosts/star-credits.ts` | New: the hook that reads on start and on focus, and the exact formatter |
| `packages/app/src/components/sidebar/star-credits-row.tsx` | New: the sidebar line, number or reason |
| `packages/app/src/components/left-sidebar.tsx` | Draws the line above the footer rows |
| `packages/app/src/i18n/resources/*.ts` | `starCredits.left` and `starCredits.unknown` in every locale, English text like stages 3-5 |

## Checks

- Fresh clone at `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`, patches `0001`-`0018`
  applied, then `git apply --check patches/0019-desktop-credits.patch`: clean.
  `git apply` of `0019`: clean.
- `git apply --reverse --check` of `0019` against the fully patched tree: clean.

## Not verified

The Electron app and the web UI were not built or run here: this machine has no
display server, and the monorepo's node install is not done. The change is
source-only and patch-verified, like stages 3-5. What to check in a real build:
the line shows the same number as `star credits`, says "Credits unknown" with a
reason when `DECA_API_KEY` is unset and there is no saved session, and stays on
one line at a narrow sidebar width.
