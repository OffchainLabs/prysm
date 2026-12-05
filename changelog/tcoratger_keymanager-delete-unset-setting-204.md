### Fixed

- Keymanager API: `DELETE /eth/v1/validator/{pubkey}/gas_limit` and `DELETE /eth/v1/validator/{pubkey}/graffiti` answer 204 when no value was set for the key, instead of 404.
