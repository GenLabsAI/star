# Star handoff ho_e4ec5be9ed5a8039d08e5ffc06f8d79c

A dirty working tree from 4sn8iji94b parked for a cloud machine.

This branch is a transport. It is not the user's branch and carries no history.

- base commit: `918dea02edf810a86dda4daaaede0b489f5be51b`
- staged tree: `796e996f8848952f32bf19a2e5f82c4d3fdaa3fa`
- tracked entries: 1946
- untracked entries: 3
- deleted paths: 1
- gitignored paths left behind: 1

Apply with `sh .star/handoff/apply.sh .star/handoff/bundle.tar <repo>`
on a clean checkout at the base commit. Delete the branch when done.

The setup step also copies this directory into the checkout's
`.git/star-handoff/`, where `return.sh` snapshots the tree back for the
laptop. That directory is inside `.git`, so it never shows in status.
