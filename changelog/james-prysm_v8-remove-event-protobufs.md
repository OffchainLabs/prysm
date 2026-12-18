### Removed

- Removed `EventHead`, `EventBlock`, `EventChainReorg`, `EventFinalizedCheckpoint`, and the `File_proto_eth_v1_events_proto` descriptor from `proto/eth/v1`. For Beacon API event JSON, use `HeadEvent`, `BlockEvent`, `ChainReorgEvent`, and `FinalizedCheckpointEvent` from `api/server/structs`, respectively.
- Removed `StateRequest`, `ProduceBlockRequest`, and `ProduceBlockResponse` from `proto/eth/v1`, along with the `File_proto_eth_v1_beacon_chain_proto` descriptor.
