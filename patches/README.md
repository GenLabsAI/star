# Star Desktop patches

Branding patches for the pinned upstream app, `getpaseo/paseo` **v0.20.2**
(commit `6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6`,
<https://github.com/getpaseo/paseo/releases/tag/v0.20.2>).

Read `docs/star-desktop-rebrand.md` first. It has the inventory, the verdict for
each item, and the questions only ccocks can answer.

## Apply

```sh
git clone https://github.com/getpaseo/paseo.git paseo
cd paseo
git checkout 6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6
for p in ../star/patches/00*.patch; do git apply "$p"; done
```

## Files

| Patch | Group |
| ----- | ----- |
| `0001-desktop-package-branding.patch` | Product and executable name, artifact names, Linux vendor and window class, protocol label, app name, window title, context-menu text |
| `0002-brand-mark-and-app-icons.patch` | Star mark, icon generator, Icon Composer document layer, in-app logo |
| `0003-app-ui-strings-and-links.patch` | 504 product-name strings across 10 locales, splash and issue links, community link, diagnostics title |

## Not in a patch, on purpose

These need a decision from ccocks, or a build:

- `appId: sh.paseo.desktop` and the `paseo://` scheme — stage 1 keeps them.
- The update feed: `publish.owner/repo` in `packages/desktop/electron-builder.yml`
  and `RELEASE_DOWNLOAD_BASE_URL` in
  `packages/app/src/desktop/updates/desktop-updates.ts`.
- `maintainer` and `homepage` metadata: need our support address and site.
- The relay defaults (`relay.paseo.sh`, `app.paseo.sh`).
- `PASEO_HOME`, `~/.paseo`, port 6767 and the bundled `paseo` CLI.
- Icon binaries (`icon.icns`, `icon.ico`, the PNGs): regenerate with
  `node assets/brand/build-app-icons.mjs`. The desktop build script now runs it.
- The placeholder star mark: our designers must approve or replace it.
- Everything in the Star repo (launcher, docs): stage 2.
