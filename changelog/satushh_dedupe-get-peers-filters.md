### Fixed

- Apply each `state` and `direction` filter value of `GET /eth/v1/node/peers` once, so repeated values no longer return duplicate peers or cost quadratic CPU.
