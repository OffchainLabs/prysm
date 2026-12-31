### Fixed

- Update `go-eth2-wallet-encryptor-keystorev4` to v1.4.1 to fix password normalization for EIP-2335 keystores. Prysm preserves characters that the previous normalization could drop, such as the dots in `Müller`. If the first decryption attempt fails, Prysm retries with the previous normalization.
- **Downgrade note.** If you add or remove a key after upgrading, Prysm saves an updated `all-accounts.keystore.json`. On downgrade, the earlier version can open that file only if both versions normalize your wallet password the same way.

### Removed

- Remove import support for keystores that use the `xor` cipher.
