### Changed

- Read up to 16 epoch directories in parallel during the data column filesystem cache warm-up. Before, the warm-up read one epoch directory at a time.
