### Changed

- Once the PQ fork is active, the validator client keeps only YAML files in its data directory: `configuration.yaml` and the XMSS `signing-protection` directory. At its first start after the fork, it moves the configuration of its EIP-3076 database (`validator.db` or `validator-client-data`) into `configuration.yaml` and renames that database with the `.pre-pq` suffix. Its BLS slashing protection is not converted.
- The XMSS signing protection moved from `<datadir>/validator-client-data/signing-protection` to `<datadir>/signing-protection`. Before the PQ fork, `--enable-minimal-slashing-protection` is respected again, and a version without the PQ fork can still run on the data directory.
