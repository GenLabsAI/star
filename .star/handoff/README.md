# Star handoff ho_1ed3d414ca9c1b6128bc85d15a564daa

A dirty working tree from 4sn8iji94b parked for a cloud machine.

This branch is a transport. It is not the user's branch and carries no history.

- base commit: `918dea02edf810a86dda4daaaede0b489f5be51b`
- staged tree: `796e996f8848952f32bf19a2e5f82c4d3fdaa3fa`
- tracked entries: 1945
- untracked entries: 4
- deleted paths: 2
- gitignored paths left behind: 1

Apply with `sh .star/handoff/apply.sh .star/handoff/bundle.tar <repo>`
on a clean checkout at the base commit. Delete the branch when done.

The setup step also copies this directory into the checkout's
`.git/star-handoff/`, where `return.sh` snapshots the tree back for the
laptop. That directory is inside `.git`, so it never shows in status.
