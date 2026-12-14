### Changed

- Skip the finalized state save at shutdown when the database already holds that state, without `--enable-state-diff`. Before, a graceful shutdown saved that state again.
