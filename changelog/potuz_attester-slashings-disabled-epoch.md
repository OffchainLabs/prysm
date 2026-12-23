### Changed

- `--reject-attester-slashings` now applies from the new `ATTESTER_SLASHINGS_DISABLED_EPOCH` config value instead of the Gloas fork epoch. It is epoch 501248 on mainnet and the Gloas fork epoch on every other network, and a chain config file that omits it defaults to its Gloas fork epoch.
