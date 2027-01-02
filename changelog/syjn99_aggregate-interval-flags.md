### Added

- Added the `aggregate_attestations_t3` metric for the third attestation aggregation of the slot.

### Fixed

- Apply the values of `--aggregate-first-interval`, `--aggregate-second-interval` and `--aggregate-third-interval`. Before, the beacon node ignored them and always used the defaults. The node now refuses to start if the values are not in increasing order or do not fit in the slot.
