### Fixed

- Reject an aggregated attestation on an attestation subnet instead of ignoring it.
- Reject a gossip aggregate that does not have exactly one committee bit before any check that ignores it.
- Validate a gossip aggregate in full when the aggregate pool lookup fails, so an aggregate with a wrong aggregation bits length is rejected.
