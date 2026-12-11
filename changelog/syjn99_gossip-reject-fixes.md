### Fixed

- Reject a gossip aggregate with a wrong aggregation bits length even when an aggregate for the same data was seen before. Before, the length mismatch in the seen check caused an IGNORE.
- Ignore partial column messages with an unknown group ID version instead of penalizing the sender.
