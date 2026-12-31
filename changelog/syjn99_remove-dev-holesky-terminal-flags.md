### Removed

- Removed the `--dev` beacon node flag. Use `--enable-backfill` instead.
- Removed the `--holesky` flag. The Holesky testnet has been shut down.
- Removed the `--terminal-total-difficulty-override`, `--terminal-block-hash-override` and `--terminal-block-hash-epoch-override` beacon node flags. A custom network can set the `TERMINAL_*` values in `--chain-config-file`.
