# Star handoff ho_d07e92dc9dffc7a4b424f26e9018fe5b, return snapshot

The working tree on the machine that just held it, captured before the
handoff returns to the laptop.

- base commit: `a8a26e57aace929e35e5d45436fe24c3ccc5a948`
- index tree: `7b303935e53a98b5f50a5a3823829bf4096cc1b9`
- worktree tree: `ff10e0c35d6ae11143544e2ab6f61fbf9fff1c52`
- branch: `star/return/ho_d07e92dc9dffc7a4b424f26e9018fe5b`

This branch is a transport. The laptop rebuilds a v1 bundle from these
files and applies it with the same verifier as the outbound direction.
