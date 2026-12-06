### Fixed

- PQ: attestation verification accepts every target epoch whose XMSS leaf fits in a uint64, as the spec does, instead of refusing target epochs from 2^29.
