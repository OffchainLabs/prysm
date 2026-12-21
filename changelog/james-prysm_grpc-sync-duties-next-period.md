### Fixed

- Fixed gRPC `GetSyncCommitteeDuties` returning the wrong sync committee for an epoch in the next sync committee period. The committee was read from a state that had already crossed the period boundary.
