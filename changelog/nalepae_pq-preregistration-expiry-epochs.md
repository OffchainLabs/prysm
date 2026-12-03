### Changed

- PQ: preregistrations expire in epochs, as in the spec. The `expiry_slot` field of `ValidatorPreregistration` and `BuilderPreregistration` is now `expiry_epoch`, and the `PREREGISTRATION_EXPIRY_SLOTS` preset is now `PREREGISTRATION_EXPIRY_EPOCHS`: 8,192 on mainnet and 8 on minimal.
