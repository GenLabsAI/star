Move this session's working tree between this machine and a cloud machine.

Use `destination: "cloud"` when the user asks to continue the work in the cloud ("move this to the cloud", "run this on an orb", "hand this off"). It publishes the session's current tree — modified, staged, untracked and deleted files — and starts the next turn for this session on a cloud machine from that tree. The conversation stays in this session.

Use `destination: "local"` when the user asks to come back ("bring this back", "move it to my laptop", "continue here"). It wakes the cloud session once so its resume step snapshots the tree, then applies that tree here. If you have edited the local tree since the handoff, the cloud tree is checked out in a side worktree instead and your edits are left alone; say where it landed.

Use `destination: "reclaim"` when the user wants to keep working locally while the cloud machine still holds the tree. It bumps the lease epoch, so a cloud bundle that arrives later is refused instead of overwriting the local work. Nothing is downloaded.

This is not a push: no branch of the user's is changed and no commit is created in their history. Bundles travel on disposable `star/handoff/<id>` branches.

A handoff is single-writer. While the cloud machine holds the tree, `destination: "cloud"` is refused (it names the holder and the expiry), because a second copy would overwrite work the cloud has not handed back. Bring it back or reclaim it first.

The tool asks for permission first because it uploads uncommitted work. Calling it while a turn is running is refused: finish or stop the turn, then move.
