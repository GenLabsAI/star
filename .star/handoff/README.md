# Star handoff ho_e4ec5be9ed5a8039d08e5ffc06f8d79c, return snapshot

The working tree on the machine that just held it, captured before the
handoff returns to the laptop.

- base commit: `918dea02edf810a86dda4daaaede0b489f5be51b`
- index tree: `796e996f8848952f32bf19a2e5f82c4d3fdaa3fa`
- worktree tree: `f6b20400b6161ce3dba8afd7fef8d80cbf263346`
- branch: `star/return/ho_e4ec5be9ed5a8039d08e5ffc06f8d79c`

This branch is a transport. The laptop rebuilds a v1 bundle from these
files and applies it with the same verifier as the outbound direction.
