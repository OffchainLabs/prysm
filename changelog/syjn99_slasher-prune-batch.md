### Fixed

- Slasher: prune attestations and proposals in batches of 10,000 keys, each in its own transaction. Before, a backlog too large to delete within the 1 minute timeout rolled back every attempt, so the slasher DB was never pruned again.
