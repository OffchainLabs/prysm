### Fixed

- Mark the block proposer and slot as seen during gossip validation, under the same lock as the check, and skip broadcasting pending-queue blocks of an already seen proposer and slot, so only one block per slot and proposer is forwarded.
