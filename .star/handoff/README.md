# Star handoff ho_d07e92dc9dffc7a4b424f26e9018fe5b

A dirty working tree from e3um88pz4g parked for a cloud machine.

This branch is a transport. It is not the user's branch and carries no history.

- base commit: `a8a26e57aace929e35e5d45436fe24c3ccc5a948`
- staged tree: `7b303935e53a98b5f50a5a3823829bf4096cc1b9`
- tracked entries: 2326
- untracked entries: 2
- deleted paths: 0
- gitignored paths left behind: 6

Apply with `sh .star/handoff/apply.sh .star/handoff/bundle.tar <repo>`
on a clean checkout at the base commit. Delete the branch when done.

The setup step also copies this directory into the checkout's
`.git/star-handoff/`, where `return.sh` snapshots the tree back for the
laptop. That directory is inside `.git`, so it never shows in status.
