### Fixed

- Fix checkpoint sync when the first slot of a fork epoch is empty.
- Reject a checkpoint state whose fork does not match the local fork schedule.
- Fix startup with `--enable-state-diff` from a checkpoint state that is after an empty slot.
