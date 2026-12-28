### Fixed

- Web3signer validators can sign Heze execution payload envelopes.
- Light client updates, headers and bootstraps are produced when the attested block is a Heze block.
- Payload attestation and proposer preferences API requests and responses report the fork of their slot instead of always `gloas`.

### Changed

- An execution payload envelope received by range or by root is dropped when its execution requests type does not match the fork of the response context.
