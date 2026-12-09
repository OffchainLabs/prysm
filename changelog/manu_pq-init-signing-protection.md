### Added

- PQ validator client: refuse to start when a key of `--xmss-keys-dir` has no signing protection record, unless `--init-signing-protection` is set. The flag creates an empty record for each of these keys.
