### Changed

- PQ: the validator client loads its validators from the ERC-8519 keystores of `--xmss-keys-dir`, named `0x<XMSS public key>.json`, with their passwords in `--xmss-secrets-dir`, named `0x<XMSS public key>.txt`. They need no Prysm wallet. The XMSS and VRF seeds now come from the ERC-8517 account seed of the keystore instead of the BLS secret key, and the XMSS tree cache on disk is named after the XMSS public key.
