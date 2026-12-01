# Telemetry events

The beacon node can export measurement events as OpenTelemetry log records, following the
[eth.telemetry 0.3 contract](https://github.com/ethDreamer/pq-measurement-spec). Only the `pq` event family is defined.

## Enabling

```sh
export OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=http://otel-collector:4317
export OTEL_EXPORTER_OTLP_LOGS_PROTOCOL=grpc
export OTEL_RESOURCE_ATTRIBUTES=eth.node.id=prysm-geth-1
export OTEL_SERVICE_NAME=prysm-bn
beacon-chain --telemetry-events=pq ...
```

- `--telemetry-events` takes a comma-separated list without spaces. An empty value, an unknown family or a repeated flag stops the node at startup.
- `eth.node.id` is required. `service.name` defaults to `prysm-bn`. `service.instance.id` is a UUID generated at every start and cannot be configured.
- The exporter is the OpenTelemetry Go logs SDK v0.19.0 with `otlploggrpc` and `otlploghttp`. The protocol is `grpc` unless `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL` or `OTEL_EXPORTER_OTLP_PROTOCOL` says `http/protobuf`.
- Endpoint, headers, compression (`gzip` or `none`), timeout and certificates come from the standard `OTEL_EXPORTER_OTLP_LOGS_*` variables, or the general `OTEL_EXPORTER_OTLP_*` ones. They are checked at startup and a value that cannot be used stops the node. A CA certificate and a client certificate with its key are applied over both protocols.
- The flag does not turn on tracing, log export, subnet subscriptions or the `--pq-measurement` experiments, and those experiments emit no events.
- The validator client emits nothing. Proving, merging, validation and publishing all run in the beacon node.

## Events

| Event | Where it is emitted |
| --- | --- |
| `pq.context` | Once, when the genesis time is known. Its `hooks` name every boundary below. |
| `pq.aggregate_received`, `pq.aggregate_processed` | Gossip validator of the aggregate topic, the aggregate subscriber and the pending attestation queue. |
| `pq.aggregate_published` | Every libp2p publish call of an aggregate. |
| `pq.operation_admitted`, `pq.operation_completed` | Every leanVM proving call: committee proofs, vote slot merges and the join of vote slot proofs for a block. A merge of one proof makes no call and is reported as reuse of its input. |
| `pq.duty_scheduled`, `pq.duty_completed` | Aggregation duties registered by a validator client, and local proposals. |
| `pq.aggregate_traffic` | One window per second and aggregate topic, from the gossipsub tracer. |

`pq.validation_batch` is never emitted, every aggregate is verified by its own call.

## Known gaps

- An aggregation duty or a proposal whose validator client never submits stays without a `pq.duty_completed`. The node cannot tell a missed duty from one served by another node.
- An aggregate built for a validator client that did not register the duty, through the gRPC `GetAggregateAndProofPQ` call or an unregistered REST request, has no duty and so no operation events.
- A publish that gossipsub drops as already delivered is recognised only while the node is subscribed to the topic.
- Messages dropped before the aggregate validator runs, for a wrong fork digest or before chain start, have no receipt event.
- `committee.state_root`, proof parameters and prover queue counters are not exposed. The effective prover thread count is known only with `--pq-prover-threads`.

## Measurement loss

| Metric | Meaning |
| --- | --- |
| `telemetry_events_generated_total` | Events generated, by family. |
| `telemetry_events_dropped_total` | Events dropped before export, by family and reason (`queue_full`, `shutdown`). |
| `telemetry_events_exported_total` | Events in batches the exporter accepted. |
| `telemetry_events_export_failed_total` | Events in batches the exporter returned an error for, delivery unconfirmed. A context record is counted only if it is still unsent at shutdown. |
| `telemetry_summary_evictions_total` | Retained state evicted before its event, by kind: `summary` (a held or deferred aggregate), `receipt` (first-receipt lookup), `redelivery` (a message delivered again after its lookup was evicted, which gets no events), `traffic` (windows) and `duty`. |

Events wait in a queue of 8192 and are exported in batches of at most 512, once a second. A full queue drops the new event, the caller never waits. A shutdown drains the queue for at most five seconds. A failed batch is not retried, except for the `pq.context` record, which is sent again with the same sequence number until an export succeeds.
