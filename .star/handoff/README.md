# Star handoff ho_f077e427cc6d3350a72c6165ab5b07d9, return snapshot

The working tree on the machine that just held it, captured before the
handoff returns to the laptop.

- base commit: `f9fbcada24a5b41ea1249ae9365d149bb7c03842`
- index tree: `bedc0683483ea93fc147e0db52d60f83899cd84a`
- worktree tree: `a99d119b20404aa10af9ac8cc9c0357fb42f0884`
- branch: `star/return/ho_f077e427cc6d3350a72c6165ab5b07d9`

This branch is a transport. The laptop rebuilds a v1 bundle from these
files and applies it with the same verifier as the outbound direction.
