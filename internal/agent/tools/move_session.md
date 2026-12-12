Move this session's working tree to a cloud machine. The move is one way.

Use `destination: "cloud"` when the user asks to continue the work in the cloud ("move this to the cloud", "run this on an orb", "hand this off"). It publishes the session's current tree — modified, staged, untracked and deleted files — and starts the next turn for this session on a cloud machine from that tree. The conversation so far moves with it, and the thread stays the same.

There is no move back to this machine. `destination: "local"` and `destination: "reclaim"` are gone: the work belongs to the cloud once it moves, and nothing downloads it again. Do not offer to bring it back.

This is not a push: no branch of the user's is changed and no commit is created in their history. Bundles travel on disposable `star/handoff/<id>` branches.

A handoff is single-writer. While the cloud machine holds the tree, `destination: "cloud"` is refused (it names the holder and the expiry), because a second copy would overwrite work the cloud already owns.

The tool asks for permission first because it uploads uncommitted work. Calling it while a turn is running is refused: finish or stop the turn, then move.
