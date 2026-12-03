### Changed

- PQ: a non-empty `X_COMMITTEE_COUNTS` now requires `PQ_FORK_EPOCH` to be the genesis epoch. The beacon node refuses to start if an entry of `X_COMMITTEE_COUNTS` is above `max(1, min(X_MAX_COMMITTEE_COUNT_PER_SLOT, N // SLOTS_PER_EPOCH // TARGET_COMMITTEE_SIZE))`, where `N` is the number of active validators of the genesis state.
