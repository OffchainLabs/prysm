### Changed

- Lower the default value of `--gc-percent` from 100 to 50 to reduce the memory usage of the beacon node. The `GOGC` environment variable is still used when the flag is not set.
- State diffs: Keep a copy of the saved anchor states in memory instead of deserializing them later. The copy shares its validator registry with the head state.
- Beacon state: Build the public key to validator index map on the first lookup instead of at the state creation. States that never look a public key up no longer pay for it.

### Added

- Run the garbage collector 80% into the slot when the heap grew by at least 20% since the last collection, to reduce the memory usage and to avoid collections during block processing and attestation. It is skipped while syncing and before a proposal of an attached validator. Use `--disable-slot-gc` to disable it. New metrics: `slot_gc_total` and `slot_gc_duration_seconds`.
