### Changed

- Lower the default value of `--gc-percent` from 100 to 50 to reduce the memory usage of the beacon node. The `GOGC` environment variable is still used when the flag is not set.
- State diffs: Keep a copy of the saved anchor states in memory instead of deserializing them later. The copy shares its validator registry with the head state.
