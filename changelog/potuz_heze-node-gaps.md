### Fixed

- Web3signer validators can sign Heze execution payload envelopes.
- Light client updates, headers and bootstraps are produced when the attested block is a Heze block.
- Payload attestation, proposer preferences and builder preferences API requests and responses report the fork of their slot instead of always `gloas`. A batch of preferences that spans a fork is submitted as one request per fork.
