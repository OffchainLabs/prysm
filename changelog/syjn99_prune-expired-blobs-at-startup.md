### Fixed

- Fix the blob directory scan, which stopped at a directory without blobs.
- Fix an overflow for very large `--blob-retention-epochs` values.
- Prune expired blobs at startup, because they were never deleted after Fulu. To keep old blobs, set `--blob-retention-epochs` before you upgrade.
