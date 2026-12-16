### Fixed

- Prevent the beacon node from crashing when blob pruning returns an error: `blobPruner.notify` now logs it instead of dereferencing a nil `pruneSummary`.
