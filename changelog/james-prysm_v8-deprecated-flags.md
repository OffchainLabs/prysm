### Removed

- Replace these beacon node flags with their current names. Keep the same values.

  | Removed flag | Replacement |
  | --- | --- |
  | `--subscribe-all-data-subnets` | `--supernode` |
  | `--enable-experimental-backfill` | `--enable-backfill` |
  | `--extend-blob-retention-epoch` | `--blob-retention-epochs` |
  | `--max-goroutines` | `--healthz-max-goroutines` |

- Remove the following flags from beacon node and validator configurations. They had no effect in v7.

  | Removed flag | Migration |
  | --- | --- |
  | `--http-modules` | Remove the flag. |
  | `--enable-db-backup-webhook` | Remove the flag. |
  | `--slasher-rpc-provider` | Remove the flag. |
  | `--slasher-tls-cert` | Remove the flag. |
  | `--interop-num-validators` | Remove the flag. Use [ethereum-package](https://github.com/ethpandaops/ethereum-package) to provision a devnet. |
  | `--interop-start-index` | Remove the flag. Use ethereum-package for devnet validator keys. |
  | `--interop-eth1data-votes` | Remove the flag. Use ethereum-package for devnet genesis. |
  | `--interop-write-ssz-state-transitions` | Remove the flag. |
  | `--track-equivocations` | Remove the flag. The beacon node tracks equivocations by default. |
  | `--disable-registration-cache` | Remove the flag. The beacon node always uses the registration cache. |

- Removed the Go help-formatting function `features.SplitAliases`.
