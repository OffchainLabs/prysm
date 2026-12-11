### Fixed

- Reject a gossip aggregate with a wrong aggregation bits length even when an aggregate for the same data was seen before. Before, the length mismatch in the seen check caused an IGNORE.
