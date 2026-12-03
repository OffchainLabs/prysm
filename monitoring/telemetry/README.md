# Telemetry events

The beacon node can export measurement events as OpenTelemetry log records, following the
[eth.telemetry 0.5 contract](https://github.com/ethDreamer/pq-measurement-spec). Only the `pq` event family is defined.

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
| `pq.aggregate_publication` | Every libp2p publish call of an aggregate, and every broadcast that failed before the call. |
| `pq.operation_admitted`, `pq.operation_completed` | Every leanVM proving call: committee proofs, vote slot merges and the join of vote slot proofs for a block. A merge of one proof makes no call and is reported as reuse of its input. |
| `pq.duty_scheduled`, `pq.duty_completed` | Aggregation duties registered by a validator client, and local proposals. |
| `pq.aggregate_traffic` | One window per second and aggregate topic, from the gossipsub tracer. |

`pq.validation_batch` is never emitted, every aggregate is verified by its own call.

Validation runs inline in the gossipsub validator callback, so `submitted` and `admission` are `not_applicable` on a processing summary. The exception is the pending queue for an aggregate whose block is unknown: that attempt carries `submitted` and an `accepted` or `rejected` admission, and the reprocessing is a new attempt on the same receipt.

## Known gaps

- An aggregation duty or a proposal whose validator client never submits stays without a `pq.duty_completed`. The node cannot tell a missed duty from one served by another node.
- An aggregate built for a validator client that did not register the duty, through the gRPC `GetAggregateAndProofPQ` call or an unregistered REST request, has no duty and so no operation events.
- A publish that gossipsub drops as already delivered is recognised only while the node is subscribed to the topic.
- Messages dropped before the aggregate validator runs, for a wrong fork digest or before chain start, have no receipt event.
- `committee.state_root`, proof parameters and prover queue counters are not exposed. The effective prover thread count is known only with `--pq-prover-threads`.

## Exporter health

These counters are on the beacon node's Prometheus endpoint and follow the contract's [exporter health](https://github.com/ethDreamer/pq-measurement-spec/blob/main/spec/exporter-health.md) rules. Every series of the enabled events exists at zero from startup.

| Metric | Unit and meaning | Name in the contract |
| --- | --- | --- |
| `telemetry_events_generated_total{event}` | Records. Counted once when the record is built, before the queue. A record that is sent again is not counted again. | `pq_measurement_generated_total{event}` |
| `telemetry_events_dropped_total{event,reason}` | Records this node gave up on, each counted once. Reasons: `queue_full`, `shutdown`, `export_rejected` (the collector rejected it in a partial response), `export_failed` (it was in a failed call). | `pq_measurement_dropped_total{event,reason}` |
| `telemetry_export_errors_total` | Failed export calls. | `pq_measurement_export_errors_total` |
| `telemetry_events_exported_total{event}` | Records the collector acknowledged. Storage behind it is not confirmed. | `pq_measurement_export_unconfirmed_total{event}` |
| `telemetry_events_export_failed_total{event}` | Records in a failed call. The same records are in the dropped counter with `export_failed`, never add the two. | none |
| `telemetry_summary_evictions_total{family,kind}` | Retained state evicted before its event, not records. Kinds: `summary` (a held or deferred aggregate), `receipt` (first-receipt lookup), `redelivery` (a message delivered again after its lookup was evicted, which gets no events), `traffic` (windows) and `duty`. | `pq_measurement_summary_evictions_total` |

One export call is one call of the SDK exporter with one batch, which goes out as one OTLP request. The exporter retries a request the collector did not answer inside that call, those attempts are not counted.

The collector's answer is read from the response itself on both transports, by a gRPC interceptor and by an HTTP round tripper, because the SDK returns a partial rejection as an error of an internal type. For a request of `N` records with `R` rejected:

- gRPC OK or HTTP 2xx with `0 <= R <= N` is an acknowledgement. `N - R` records count as exported and `R` as dropped with `export_rejected`. It is not a failed call, also when every record is rejected, and nothing is sent again. A message with `R = 0` changes nothing.
- A count outside the request, a body that cannot be decoded, an error status or a timeout is one failed call. Its records count as dropped with `export_failed`.
- A response names no records. When a rejected request held one event name the drops are counted under it, otherwise under `event="unknown"`, and so are the records it did acknowledge.

Events wait in a queue of 8192 and are exported in batches of at most 512, once a second. A full queue drops the new event, the caller never waits. A shutdown drains the queue for at most five seconds. The records of a failed call are not sent again, except for `pq.context`, which stays in the next batches with the same sequence number until a collector answers. It counts as dropped only if it is still unsent at shutdown. A context the collector rejected in a partial response is not sent again.
