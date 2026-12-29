### Deprecated

- `--enable-historical-state-representation` has no effect. Databases that already use this schema still work, but a later release will remove support for them and the node must then be resynced. Use `--enable-state-diff` with a new `--datadir` instead, or `--enable-archive` to keep all historical states.
