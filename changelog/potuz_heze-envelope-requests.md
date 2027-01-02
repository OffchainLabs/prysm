### Added

- Added the Heze execution payload envelope types, which carry the EIP-8483 execution requests, to gossip, req/resp, the database, the engine API and the validator APIs.

### Fixed

- The validator client checks a self-build execution payload envelope against the block it proposed, and its bid, before signing it.
