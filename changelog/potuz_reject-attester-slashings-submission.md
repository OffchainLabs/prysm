### Changed

- The attester slashing submission endpoint now refuses slashings from the Gloas fork onwards when `--reject-attester-slashings` is enabled, instead of adding them to the pool and broadcasting them.
