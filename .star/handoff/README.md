# Star handoff ho_c7b4dda7a32d94e4d735a121f39181e2

A dirty working tree from 4sn8iji94b parked for a cloud machine.

This branch is a transport. It is not the user's branch and carries no history.

- base commit: `7f2c0a8bba4f75ee0baa3034edcbc19f62c3a89b`
- staged tree: `2da18cdbd804cc0b49cfd638cb04b7b59c073b62`
- tracked entries: 2200
- untracked entries: 2
- deleted paths: 0
- gitignored paths left behind: 6

Apply with `sh .star/handoff/apply.sh .star/handoff/bundle.tar <repo>`
on a clean checkout at the base commit. Delete the branch when done.

The setup step also copies this directory into the checkout's
`.git/star-handoff/`, where `return.sh` snapshots the tree back for the
laptop. That directory is inside `.git`, so it never shows in status.
