### Fixed

- Reject gRPC `SubmitAttesterSlashing` and `SubmitAttesterSlashingElectra` requests from `ATTESTER_SLASHINGS_DISABLED_EPOCH` when `--reject-attester-slashings` is enabled, and evaluate the disabled check before computing slashable indices in attester slashing gossip validation.
