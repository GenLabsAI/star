# Star handoff ho_b2afad8693e699ff77bda1ff1658c52d, return snapshot

The working tree on the machine that just held it, captured before the
handoff returns to the laptop.

- base commit: `16119a53160f3972410c2a99bb101ba7f5e64159`
- index tree: `478afd0f87898b5acf2ee2e0806e5b43d1d9cffa`
- worktree tree: `60c67ddf314d6a64daf9c4044d28b18ce2391390`
- branch: `star/return/ho_b2afad8693e699ff77bda1ff1658c52d`

This branch is a transport. The laptop rebuilds a v1 bundle from these
files and applies it with the same verifier as the outbound direction.
