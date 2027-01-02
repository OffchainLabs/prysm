### Changed

- Skip exited validators with zero effective balance in the registry update and effective balance walks of epoch processing.
- Return early from `ProcessSlashings` when the slashings vector sums to zero.
