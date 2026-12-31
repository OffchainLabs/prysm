### Changed

- `--reject-attester-slashings` now applies from the new `ATTESTER_SLASHINGS_DISABLED_EPOCH` config value instead of the Gloas fork epoch: epoch 501248 on mainnet, 373880 on Sepolia and 148672 on Hoodi. A network that does not set it, including a chain config file that omits it, never applies it.
