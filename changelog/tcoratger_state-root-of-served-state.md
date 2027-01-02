### Fixed

- Return the root of the state that the other state endpoints serve from `/eth/v1/beacon/states/{state_id}/root` for an empty slot, a slot with an orphaned block, and `finalized` or `justified` when the first slot of the checkpoint epoch is empty, and serve the state at an empty slot for its state root.
