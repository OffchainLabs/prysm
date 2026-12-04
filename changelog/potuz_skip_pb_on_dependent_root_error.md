### Fixed
- Skip proposer boost instead of failing the forkchoice insert when the dependent root lookup fails, which broke initial sync batches that finalize and reach the current slot.
