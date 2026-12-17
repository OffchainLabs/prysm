### Fixed

- Ignore, not reject, a gossip aggregate whose block is outside forkchoice.
- Reject a Gloas gossip block whose parent is outside forkchoice before the parent payload check.
- Reject a gossip blob or data column sidecar whose parent is stored but outside forkchoice, instead of ignoring it and requesting the parent again.
