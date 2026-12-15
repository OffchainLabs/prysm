### Fixed

- Skip a blob file whose block root is already cached under another epoch during the blob cache warm-up, instead of stopping the warm-up and leaving later blobs uncached.
