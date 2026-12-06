### Fixed

- With `--min-sync-peers=0`, a node behind the current slot at startup syncs from the peers that connect within 30 seconds, and enters regular sync without syncing only if none does.
