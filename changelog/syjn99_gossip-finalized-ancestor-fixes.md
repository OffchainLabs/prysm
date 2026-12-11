### Fixed

- Ignore, not reject, a gossip aggregate whose block is outside forkchoice.
- Reject a Gloas gossip block whose parent is outside forkchoice before the parent payload check.
