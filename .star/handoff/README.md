# Star handoff ho_f077e427cc6d3350a72c6165ab5b07d9

A dirty working tree from 4sn8iji94b parked for a cloud machine.

This branch is a transport. It is not the user's branch and carries no history.

- base commit: `f9fbcada24a5b41ea1249ae9365d149bb7c03842`
- staged tree: `bedc0683483ea93fc147e0db52d60f83899cd84a`
- tracked entries: 2053
- untracked entries: 41
- deleted paths: 0
- gitignored paths left behind: 11

Apply with `sh .star/handoff/apply.sh .star/handoff/bundle.tar <repo>`
on a clean checkout at the base commit. Delete the branch when done.

The setup step also copies this directory into the checkout's
`.git/star-handoff/`, where `return.sh` snapshots the tree back for the
laptop. That directory is inside `.git`, so it never shows in status.
