# Star handoff ho_1263ba5a331675243f441f83cf7b009b, return snapshot

The working tree on the machine that just held it, captured before the
handoff returns to the laptop.

- base commit: `918dea02edf810a86dda4daaaede0b489f5be51b`
- index tree: `1ada5502b3c72b70bbec9a29d7d5930d97436df2`
- worktree tree: `ffe3c8cce3de3d50285f5cfacfcd23339af39aab`
- branch: `star/return/ho_1263ba5a331675243f441f83cf7b009b`

This branch is a transport. The laptop rebuilds a v1 bundle from these
files and applies it with the same verifier as the outbound direction.
