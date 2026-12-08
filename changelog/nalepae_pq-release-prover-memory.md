### Fixed

- PQ: the leanVM library returns the memory it frees to the kernel after 5 seconds. A beacon node no longer holds the peak of its largest proof, which got it OOM-killed (#18034).
