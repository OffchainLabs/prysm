### Fixed

- `GET /eth/v1/beacon/states/{state_id}/committees`: return 400 for an epoch more than one epoch after the state epoch, whose shuffling the state cannot determine yet.
