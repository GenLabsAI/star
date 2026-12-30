# Rollback: pull a bad release

Use this if a release breaks install, launch, update, or sign-in. The goal is simple: make the bad tag no longer the latest release, put `latest` back on the previous good tag, and tell people what to run. `star` and its updater both read the GitHub "latest release" endpoint, so marking the release is what stops new installs and updates.

## 1. Find the bad and good tags

```sh
gh release list --repo GenLabsAI/star --limit 10
```

Note the bad tag (for example `v0.1.256`) and the last good tag before it (for example `v0.1.255`).

## 2. Stop the bad release being `latest`

Pick one path.

**If the release is broken and should not stay listed:** delete the release in the GitHub UI (Releases, then the tag's release, Delete). You can keep the git tag so history stays. This is reversible: you can republish a release from the same tag later.

```sh
gh release delete v0.1.256 --repo GenLabsAI/star --cleanup-tag=false
```

`--cleanup-tag=false` keeps the git tag. Omit it only if you also want the tag gone.

**If you want the release to stay visible as a bad build:** mark it as a pre-release. GitHub will not treat it as `latest`, and installed copies stop offering it.

```sh
gh release edit v0.1.256 --repo GenLabsAI/star --prerelease
```

Note: `gh release create` in this repo does not set a prerelease flag, so a normal published release is always eligible for `latest`. All new releases are also newer by version number, so marking older releases cannot undo a newer bad one. Fix the bad one first.

## 3. Point `latest` back to the previous good tag

After the bad release is deleted or marked prerelease, GitHub picks the most recent published non-prerelease release as `latest`. If that is not the good tag you want, set it explicitly.

In the GitHub UI: open the good release (`v0.1.255`), Edit, tick "Set as the latest release", Update.

Or with the CLI:

```sh
gh release edit v0.1.255 --repo GenLabsAI/star --latest
```

Check it:

```sh
gh release view --repo GenLabsAI/star --json tagName,isLatest
```

`tagName` must be the good tag and `isLatest` must be `true`.

## 4. Tell people

Tell people quickly and plainly. Use your own voice, but include:

- Which version is bad (`v0.1.256`).
- What is wrong in one sentence, and what happens if they keep it.
- What to do now, with exact commands.

Suggested text:

> We pulled `v0.1.256` because [WHAT BROKE]. If you installed it, reinstall the previous release:
>
> **macOS / Linux:**
> `curl -fsSL https://raw.githubusercontent.com/GenLabsAI/star/main/install.sh | sh -s -- --tag v0.1.255`
>
> **Windows:**
> `powershell -ExecutionPolicy Bypass -File star-install.ps1 -Tag v0.1.255`
>
> If `star` already updated itself, the next fixed release will replace it. To stop updates until then, run `star --auto-update off`.
>
> Sorry about the noise. We will post when a fixed release is out.

Also post the same note in the same places you posted the launch: the announcement thread, the repo, and any chat or Discord channel. Do not delete the launch post; edit it or add a reply so people who already saw it find the fix.

## 5. Before the next release

- Fix the cause on the branch. Do not reuse the bad tag.
- Add a check that would have caught it.
- Read [known-issues.md](known-issues.md) and update it if the issue changes what users should know.
- If the bad release shipped Star Desktop files, say in the notice whether the desktop app is affected or only the terminal install.

## 6. What rollback does not do

- It does not remove `star` from anyone's machine. Users who already installed the bad version keep it until they reinstall or update.
- It does not erase the GitHub tag or its assets unless you delete the tag too.
- It does not change the `latest-linux.yml`, `latest-mac.yml`, and `latest.yml` (Windows) update manifests inside the bad release. Those only matter if the app already fetched them. The next good release overwrites the feed for the app.
