### Fixed

- When the execution client has no payload body for a requested block (for instance after it pruned its history), answer `BeaconBlocksByRange` with `ResourceUnavailable` instead of `ServerError` and skip the block in `BeaconBlocksByRoot`, logging at debug level instead of error.
