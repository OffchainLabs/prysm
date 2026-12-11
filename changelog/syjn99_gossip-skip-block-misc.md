### Fixed

- Accept Gloas proposer preferences whose proposal epoch is within the clock disparity of the next epoch, as the gossip spec allows.
- Reject Gloas data column sidecars whose block failed validation, instead of queueing and ignoring them.
