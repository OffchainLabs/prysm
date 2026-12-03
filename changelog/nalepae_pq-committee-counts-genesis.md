### Changed

- PQ: a non-empty `X_COMMITTEE_COUNTS` now requires `PQ_FORK_EPOCH` to be the genesis epoch. With `N` the number of active validators of the genesis state, the beacon node refuses to start if an entry `C` of `X_COMMITTEE_COUNTS` is above `max(1, min(X_MAX_COMMITTEE_COUNT_PER_SLOT, N // SLOTS_PER_EPOCH // TARGET_COMMITTEE_SIZE))`, if `N` is below `SLOTS_PER_EPOCH * C`, or if `ceil(N / (SLOTS_PER_EPOCH * C))` is above `MAX_VALIDATORS_PER_COMMITTEE`.
