### Added

- Added hidden `--reject-attester-slashings` flag, enabled by default, that treats blocks from the Gloas fork onwards containing attester slashings as invalid: they are rejected over gossip, never imported, and attester slashings are never packed in proposed blocks. Attester slashings received over gossip are ignored from Gloas onwards.
