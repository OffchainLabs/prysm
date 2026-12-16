### Removed

- Removed the beacon node gRPC method `BeaconChain.ListValidatorBalances`. Use the Beacon API at `/eth/v1/beacon/states/{state_id}/validator_balances` to retrieve validator indices and balances. For validator status, use `/eth/v1/beacon/states/{state_id}/validators`.
- Removed the beacon node gRPC method `Health.StreamBeaconLogs`. Read beacon node logs from the process output or its configured log file.
