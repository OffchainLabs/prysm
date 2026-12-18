### Fixed

- Slasher: move between span chunks using real epochs, so min and max span updates cover the right epochs once the current epoch exceeds the history length, and refuse span distances that do not fit in a uint16.
