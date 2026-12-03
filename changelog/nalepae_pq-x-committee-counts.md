### Added

- PQ: `X_COMMITTEE_COUNTS` rotates the committee count of a PQ slot. Each entry is held for 8 epochs from genesis, then the list wraps. An empty list keeps `X_MAX_COMMITTEE_COUNT_PER_SLOT`. A config file is refused if an entry is not an unsigned integer, not a power of two, above `X_MAX_COMMITTEE_COUNT_PER_SLOT` or repeated.
