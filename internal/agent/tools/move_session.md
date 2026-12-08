Move this session's working tree to a cloud machine.

Use this when the user asks to continue the work in the cloud ("move this to the cloud", "run this on an orb", "hand this off"). It publishes the session's current tree — modified, staged, untracked and deleted files — and starts the next turn for this session on a cloud machine from that tree. The conversation stays in this session.

This is not a push: no branch of the user's is changed and no commit is created in their history. The bundle travels on a disposable `star/handoff/<id>` branch.

The move is one way. There is no way to move the session back to the laptop, and the local checkout is left as it is.

The tool asks for permission first because it uploads uncommitted work. Calling it while a turn is running is refused: finish or stop the turn, then move.
