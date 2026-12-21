### Changed

- Reject `GET /eth/v1/beacon/blob_sidecars/{block_id}` for Gloas and later blocks with 400. Use `/eth/v1/beacon/blobs/{block_id}` instead.
