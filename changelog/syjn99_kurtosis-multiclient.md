### Ignored

- Kurtosis multi-client test (Prysm and Lighthouse) with Assertoor checks, run by `make e2e kurtosis-multiclient` and the `E2E (Kurtosis)` workflow.
- Legacy `TestEndToEnd_MainnetConfig_MultiClient` e2e test and the `multiclient` scenario of `make e2e`.

### Fixed

- Images from the root `Dockerfile` did not build with the latest Go 1.26 and did not start in the Kurtosis ethereum-package.
