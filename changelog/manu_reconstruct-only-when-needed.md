### Fixed

- Do not reconstruct data columns when all the sampled ones are already stored (for instance with `--semi-supernode`), as the result was always thrown away.

### Changed

- Start the data columns reconstruction once no new column has arrived for 150 to 250 ms, instead of at a random time in the first 2 seconds of the slot. From Gloas, columns arrive later in the slot, and the previous delay had no effect.
