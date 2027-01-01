### Removed

- Removed the Prysm web UI and its bundled `prysm-web-ui` assets from the validator client.
- Removed the web-only `/v2/validator/*` HTTP API, including `/v2/validator/initialize`. Use the keymanager API under `/eth/v1/*` and the `validator accounts`, `validator wallet` and `validator slashing-protection` commands instead.
- Removed the `/api` path prefix alias. Requests such as `/api/eth/v1/keystores` now return 404. Use `/eth/v1/*` directly.

### Changed

- `--web` is now a hidden, deprecated alias of `--rpc`. It starts the HTTP API and logs a warning. Use `--rpc` instead.
- `--rpc=false` now keeps the HTTP API off. Before, any value of `--rpc` started it.
- `--write-wallet-password-on-web-onboarding` is now a hidden, deprecated no-op.
- `validator web generate-auth-token` is now `validator generate-auth-token`. It writes the token to `--keymanager-token-file`, or to `auth-token` in `--wallet-dir` if that flag is not set. The validator client reads the same path. The old command logs `unrecognized argument: web` but exits 0, so scripts that use it do not fail.
- The validator client no longer waits for a wallet to be created at runtime. Without a wallet it now exits with code 1 at startup, even with `--rpc`. Web3Signer setups (`--validators-external-signer-url`) do not need a wallet.
- The validator client no longer prints the web UI login URL. The auth token log line now reads `Validator Client auth token for API authentication set at <path>`.
- The default `--http-cors-domain` no longer includes the `prysm-web-ui` development origins (ports 3000, 4200 and 4242). The default is now port 7500 only.

### Ignored

- Removed the dead gRPC auth token interceptor and the validator client methods that only the web UI handlers called.
