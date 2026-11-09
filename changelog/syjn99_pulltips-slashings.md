### Fixed

- Fork choice now recomputes the unrealized checkpoints of a block that contains slashings, instead of reusing its parent's. Slashings can lower the unslashed target balance, so the block can have a lower unrealized justification than its parent.
