### Changed

- Execution payload envelopes are stored, served, synced and backfilled through the read-only envelope interfaces instead of the Gloas protobuf types.

### Fixed

- An execution payload envelope received over req/resp is rejected when its context bytes are not the fork digest of its slot.
