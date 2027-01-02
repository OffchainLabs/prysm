### Removed

- Removed the `--dev` beacon node flag. Use `--enable-backfill` instead.
- Removed support for the Holesky testnet, which has been shut down: the `--holesky` flag, the built-in config and the `holesky` network in `prysmctl p2p` and `pcli`.
- Removed the `--terminal-total-difficulty-override`, `--terminal-block-hash-override` and `--terminal-block-hash-epoch-override` beacon node flags. A custom network can set the `TERMINAL_*` values in `--chain-config-file`.
