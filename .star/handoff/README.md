# Star handoff ho_6cff9e67110e666fe7f0dfccda9adc30, return snapshot

The working tree on the machine that just held it, captured before the
handoff returns to the laptop.

- base commit: `516f2837243ced297daf98797a8ae1069be625b6`
- index tree: `edcb2d78a713dfe31d26e3983a588a605b0a757a`
- worktree tree: `aee7e09ab5c14eded7ae19ff53cebd74eef04803`
- branch: `star/return/ho_6cff9e67110e666fe7f0dfccda9adc30`

This branch is a transport. The laptop rebuilds a v1 bundle from these
files and applies it with the same verifier as the outbound direction.
