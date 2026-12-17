### Added

- Added hidden `--reject-attester-slashings` flag, enabled by default, that treats blocks from the Gloas fork onwards containing an attester slashing that does not have exactly one attesting index in each of its attestations as invalid: they are rejected over gossip and never imported. Such slashings are ignored over gossip and never packed in proposed blocks.
