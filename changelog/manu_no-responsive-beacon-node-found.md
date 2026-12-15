### Changed

- Validator client: when no beacon node is ready, log why (unreachable, syncing, optimistic because the execution client is not synced, or not ready) instead of always logging "No responsive beacon node found". With several REST endpoints, each endpoint is checked and logged on its own.

### Fixed

- The gRPC health endpoint reports a synced but optimistic beacon node as "node is optimistic" instead of "node is syncing".
