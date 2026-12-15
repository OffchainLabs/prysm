### Fixed

- Light client updates now carry the genesis block as the finalized header when the genesis block is finalized at a later epoch. Before, Prysm failed to create the update.
