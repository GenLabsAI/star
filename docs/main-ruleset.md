# Ruleset for `main` — apply once, by hand

This is the server-side half of the branch policy in
[`AGENTS.md`](../AGENTS.md#branch-and-release-policy). An agent cannot apply
it: it needs repository admin rights. `ccocks` does it once, and from then on
it holds for every clone, every script and every agent. Until then the only
guard is the local `.githooks/pre-push` speed bump, which `--no-verify`
skips.

## Apply it

1. Open https://github.com/GenLabsAI/star/settings/rules/new?target=branch
   (Settings → Rules → Rulesets → **New ruleset** → **New branch ruleset**).
2. **Ruleset name**: `main is review-gated`
3. **Enforcement status**: `Active`
4. **Bypass list**: leave it empty. This is the "do not allow bypassing"
   part — if an admin or the org owner is listed, they can still push
   straight to `main`. If GitHub pre-fills an administrator entry, remove
   it; do not add the release workflow either.
5. **Target branches** → **Add target** → **Include by pattern** →
   `refs/heads/main`. Keep the pattern to `main` alone: a ruleset that also
   covered `refs/tags/*` would stop `release.yml` from pushing `v0.1.N` with
   the Actions token.
6. Tick these rules:
   - **Require a pull request before merging**
     - Required approvals: `1`
     - Dismiss stale pull request approvals when new commits are pushed ✔
     - Require conversation resolution before merging ✔ (optional)
     - Require review from Code Owners — skip: the repo has no `CODEOWNERS`
       file, and this rule refuses to save while it names nobody.
   - **Block force pushes** ✔
   - **Restrict deletions** ✔
   - Require status checks — optional. If you want it, add the checks after
     one green PR so the picker offers their real names (`build`, `ci`,
     `lint`); a misspelled name blocks every merge with "waiting for
     status".
   - Require linear history, Require signed commits, Require deployments —
     leave off unless the team already uses them.
7. **Create**.

## Why this, specifically

`release.yml` triggers on `push` to `main`: every push computes the next
`v0.1.N`, builds each platform bundle, pushes the tag and publishes the
GitHub release. v0.1.196 shipped an unreviewed feature because an agent
could push `main` directly — `AGENTS.md` told it that was expected, and the
release pipeline treated the push as a release. A ruleset that requires one
approving review with no bypass list is what stops the repeat: nothing
reaches `main` without a human merge, so no tag can be cut from an unmerged
commit.

## Check it works

From a scratch clone, with your normal credentials:

```sh
git clone https://github.com/GenLabsAI/star.git /tmp/star-ruleset-check
cd /tmp/star-ruleset-check
git commit --allow-empty -m "chore: ruleset check"
git push origin HEAD:main   # expect: rejected, GH013 / "protected branch"
```

If the push is accepted, the ruleset is not active, the pattern does not
match `refs/heads/main`, or your account is on the bypass list. Then remove
the clone.

The release path must keep working: merge one PR and confirm `release.yml`
runs and pushes its tag. A tag push is not a branch push, so a `main`-only
ruleset leaves it alone — and a release cut from a merge is the only way a
tag should appear.

## Decide

Two choices only a human can make:

- **Who may approve and merge.** The ruleset fixes the count at one, not the
  person. If only `ccocks` should merge, keep merge rights to that account
  rather than adding a `CODEOWNERS` file, which requests a second, separate
  review.
- **Whether every merge should release.** Today a merge to `main` publishes
  a version immediately. If some merges should not ship, that needs a
  change to `release.yml` (release from a tag instead of a branch push), not
  a different ruleset.
