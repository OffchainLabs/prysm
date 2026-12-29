### Fixed

- Compute the same epoch transition only once when several callers need it at the same time, and reuse the cached result.
