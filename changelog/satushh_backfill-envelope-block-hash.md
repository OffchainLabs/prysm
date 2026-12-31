### Fixed

- Stop envelope backfill from rejecting payloads that carry a transaction type the pinned go-ethereum cannot decode: block hashes are now verified with `blockhash.Compute` over the raw transaction bytes, as on gossip.
