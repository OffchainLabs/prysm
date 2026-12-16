### Changed

- The beacon node and validator now reject unknown flag names in the first YAML document of `--config-file`. The startup error identifies the command, the file, and the unknown key. Remove the key or use a registered flag name or alias.
- Downloads for remote flag configurations have a 30-second timeout and an 8 MiB response size limit.
