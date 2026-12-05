### Added

- Added hidden `--reject-attester-slashings` flag that treats blocks containing attester slashings as invalid: they are rejected over gossip, never imported, and attester slashings are never packed in proposed blocks.
