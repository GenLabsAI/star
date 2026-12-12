# Star Desktop — stage 3: hide Tailscale, the Claude theme, and terminal profiles

Issue: [#51](https://github.com/GenLabsAI/star/issues/51), stage 3.
Base: stage 2 (`freebuff/c3124790c76df55063dc9845`, `175b596e1`), Paseo pinned at
**v0.20.2** (`6d9c2f71`).

ccocks: *"Disable the following features on the UI (just hide them, keep them
incase we want to bring them back)."* Nothing here is deleted. Each hidden
feature keeps its code, its tests, and its saved state.

## The one place that decides what is visible

`patches/0007-…patch` adds **`packages/app/src/feature-flags.ts`** to the Paseo
tree. Every surface reads that module, so there is no second list of conditions
in the views.

| Flag | Default | Hides |
| --- | --- | --- |
| `tailscale` | `false` | The Tailscale settings row, the Tailscale host label, the Tailscale device status, the "Set up Tailscale" link in relay pairing, and Tailscale Funnel in the Tunnel menu |
| `claudeTheme` | `false` | The Claude theme in the theme catalog (Settings → Appearance and Command Center) |
| `terminalProfiles` | `false` | Every terminal profile in every launch list: New workspace, the workspace tab menu, and the workspace actions menu |

Turn one back on by editing its line in `feature-flags.ts`:

```ts
export const SHOW_FEATURES: FeatureFlags = {
  tailscale: false, // -> true
  claudeTheme: false, // -> true
  terminalProfiles: false, // -> true
};
```

`startableTerminalProfiles()` in the same file is the single filter for the
profile lists; with the flag off it returns an empty list, so the profile group
disappears instead of showing disabled rows.

## What a user can start now

- ACP agents (Star first), from the agent and chat lists.
- A normal Terminal, which runs the daemon's shell with no profile.
- The Browser, in the desktop app.

The default Paseo profiles (Claude Code, Codex, OpenCode, Pi) and any profiles a
user already created stay in `daemon.terminalProfiles`; they are not launched
and they are not deleted.

Profiles remain editable under Settings → Host → Terminal profiles. That page
edits stored profiles; it does not start one. Keeping it means the profiles are
still there, with their settings, for the day the flag comes back.

## What Tailscale hiding does not do

The daemon still speaks Tailscale, and a user can still type a Tailscale address
in **Add host**. What is gone is every place the app itself shows or names it:
the settings switch, the "Tailscale" host connection kind (a Tailscale endpoint
now reads as **Direct** with its address), the "Tailscale" device transport label
(a Tailscale device now reads as **Direct**), and the Tailscale relay-pairing
docs link. Turning the flag on restores the old labels because the detection code
(`isTailscaleEndpoint`) is untouched.

## A saved Claude theme

Only the catalog is filtered. `THEME_OPTIONS`, `THEME_TO_UNISTYLES` and
`REGISTERED_THEMES` still contain `claude` / `darkClaude`, so a user whose saved
setting is `claude` keeps that theme after the update. The theme list has no
selected row for them until they pick another theme; that is the cost of hiding
the entry without changing the saved setting.

## Proof

`proof/` holds 1700×1000 frames of the running web UI, flags off and on:

- `01-settings-no-tailscale.png` — Settings → Host → Devices, with the Pair a
  device sheet open: Relay only.
- `02-theme-list-no-claude.png` — Settings → Appearance, theme catalog: System,
  Light, Dark, Zinc, Midnight, Ghostty, Pure black.
- `03-launch-menu-default.png` — the workspace New tab chooser: Agent and
  Terminal (and Diff), no terminal profiles.
- `04-settings-with-tailscale.png`, `05-theme-list-with-claude.png`,
  `06-launch-menu-with-profiles.png` — the same three screens with all three
  flags `true`; Tailscale, Claude, and the four profiles are back.

These frames come from the web bundle that the daemon serves. That bundle does
not offer the **Browser** tab: Paseo enables it only inside the Electron desktop
shell (`getIsElectron()`). The desktop shell was not built here, so the chooser
frames show Agent, Terminal, and Diff, not Browser. The change does not touch
the Browser entry.

## Checks

Run in a checkout of the pinned tag with patches 0001–0007 applied:

- `npm run typecheck --workspace=@getpaseo/app` — pass
- `npx vitest run` on `feature-flags`, `connection-display`, `device-display`,
  `theme-options`, and the launcher tests — pass
- Patches 0001–0007 apply in order to a fresh checkout of `6d9c2f71` — pass

Not verified: the desktop shell (Electron) was not built or run here, and no
frame shows the Browser row, which exists only in that shell.

One surface is not reachable from the app: a host still accepts Tailscale
connections, and its daemon still loads the `tailscale-funnel` plugin. Only what
the app lists and shows is hidden.
