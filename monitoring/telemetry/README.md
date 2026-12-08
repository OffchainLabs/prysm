# Telemetry events

The beacon node can export measurement events as OpenTelemetry log records, following the
[eth.telemetry 0.6 contract](https://github.com/ethDreamer/pq-measurement-spec). Two event families are defined: `pq` for aggregates, proofs and duties, and `cl` for signed beacon blocks and signed execution payload envelopes.

## Enabling

```sh
export OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=http://otel-collector:4317
export OTEL_EXPORTER_OTLP_LOGS_PROTOCOL=grpc
export OTEL_RESOURCE_ATTRIBUTES=eth.node.id=prysm-geth-1
export OTEL_SERVICE_NAME=prysm-bn
beacon-chain --telemetry-events=pq,cl ...
```

- `--telemetry-events` takes a comma-separated list without spaces. An empty value, an unknown family or a repeated flag stops the node at startup.
- `eth.node.id` is required. `service.name` defaults to `prysm-bn`. `service.instance.id` is a UUID generated at every start and cannot be configured.
- The exporter is the OpenTelemetry Go logs SDK v0.19.0 with `otlploggrpc` and `otlploghttp`. The protocol is `grpc` unless `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL` or `OTEL_EXPORTER_OTLP_PROTOCOL` says `http/protobuf`.
- Endpoint, headers, compression (`gzip` or `none`), timeout and certificates come from the standard `OTEL_EXPORTER_OTLP_LOGS_*` variables, or the general `OTEL_EXPORTER_OTLP_*` ones. They are checked at startup and a value that cannot be used stops the node. A CA certificate and a client certificate with its key are applied over both protocols.
- The flag does not turn on tracing, log export, subnet subscriptions or the `--pq-measurement` experiments, and those experiments emit no events.
- The validator client emits nothing. Proving, merging, validation and publishing all run in the beacon node.

## PQ events

| Event | Where it is emitted |
| --- | --- |
| `pq.context` | Once, when the genesis time is known. Its `aggregate_transports` entry names the receipt and publish boundaries of the transport in use, and its `hooks` name the other boundaries below. |
| `pq.aggregate_received`, `pq.aggregate_processed` | Gossip validator of the aggregate topic, the aggregate subscriber and the pending attestation queue. |
| `pq.aggregate_publication` | Every libp2p publish call of an aggregate, and every broadcast that failed before the call. |
| `pq.operation_admitted`, `pq.operation_completed` | Every leanVM proving call: committee proofs, vote slot merges and the join of vote slot proofs for a block. A merge of one proof makes no call and is reported as reuse of its input. |
| `pq.duty_scheduled`, `pq.duty_completed` | Aggregation duties registered by a validator client, and local proposals. |
| `pq.aggregate_traffic` | One window per second and aggregate topic, from the gossipsub tracer. |

`pq.validation_batch` is never emitted, every aggregate is verified by its own call.

Validation runs inline in the gossipsub validator callback, so `submitted` and `admission` are `not_applicable` on a processing summary. The exception is the pending queue for an aggregate whose block is unknown: that attempt carries `submitted` and an `accepted` or `rejected` admission, and the reprocessing is a new attempt on the same receipt.

## PQ aggregates over Waggle

A node that starts the WOOF engine declares `aggregate_transports.waggle` in its context, in place of `gossipsub`, with the push phase and request delay of the engine's configuration. Every aggregate reference then carries `transport: waggle` and the WOOF AggregateID (`slot`, `aggregator_index`, `woof_header_root`), from publication and receipt through processing and the `reused_messages` of a proposal. The gossipsub aggregate records and `pq.aggregate_traffic` are not emitted for these aggregates.

| Event or field | Where it is taken |
| --- | --- |
| `pq.aggregate_received` | `Engine.complete`, after the proof was rebuilt and before the aggregate is handed to validation. `received` is that instant, not the first chunk. |
| `reconstruction_ready` | `Engine.addChunk`, at the retention of the last missing chunk. |
| `waggle_progress` | `header_ready` at `Engine.receiveFirstPiece`, `first_valid_piece` and the 64 `piece_offsets_us` at the first retention of each chunk. Up to 4096 open trackers carry a vector, one above that reports its outcome without it and is counted in `telemetry_summary_evictions_total` with kind `waggle_progress`. |
| `pq.aggregate_receive_incomplete` | A tracker that ends without a complete aggregate: `expired` with `timeout` when its tracking window ends, `expired` with `evicted` when another header of the same aggregator replaces it or no peer refers to a headerless tracker, `failed` with `assembly_error` when the proof does not rebuild, `cancelled` when the node's own aggregate replaces a headerless tracker. |
| `pq.aggregate_publication` | Around `Engine.Publish`. A nil return is `accepted`, an aggregate the engine already holds is `suppressed` with `stale`, a closed engine is `failed` with `shutdown`, a caller context that ends while the request waits for the engine loop is `unknown`. |

Telemetry calls run on the engine loop, keep one small struct per tracker and never wait on the exporter.

## Known gaps of the PQ events

- An aggregation duty or a proposal whose validator client never submits stays without a `pq.duty_completed`. The node cannot tell a missed duty from one served by another node.
- An aggregate built for a validator client that did not register the duty, through the gRPC `GetAggregateAndProofPQ` call or an unregistered REST request, has no duty and so no operation events.
- A publish that returns without error is `accepted`, which does not prove that a peer was sent the message. Gossipsub also returns without error when it skips a message it already delivered, and reports that to nobody for a local publish, so `duplicate_suppressed` is never used and the duty closes as `published`.
- `origin_dispatch` is `not_exposed` on an accepted publication. Gossipsub pushes the message to its peer queues on its own event loop and that push is not tied back to the publish call. The context declares `acceptance` as `unknown` for the same reason.
- Messages dropped before the aggregate validator runs, for a wrong fork digest or before chain start, have no receipt event.
- On Waggle, `origin_dispatch` is `not_exposed`. The engine hands chunks to go-waggle `Topic.SendMessage`, which returns nothing about the peer queue, and the engine reports no recipient count.
- On Waggle, `sizes.ssz_bytes` and `sizes.compressed_payload_bytes` are `not_exposed`, and Waggle bytes are not counted anywhere. `pq.aggregate_traffic` is a gossipsub measure and the bandwidth profile of the spec is not implemented.
- Trackers still open when the WOOF engine closes get no `pq.aggregate_receive_incomplete`. A rejected chunk or header and a request that timed out leave the tracker open and are not reported on their own.
- `committee.state_root`, proof parameters and prover queue counters are not exposed. The effective prover thread count is known only with `--pq-prover-threads`.

## CL events

The `cl` family has its own context and shares the process-wide `event_seq` with `pq`.

| Event | Where it is emitted |
| --- | --- |
| `eth.cl.context` | Once, when the genesis time is known. Its `coverage` declares every hook below per object kind. |
| `eth.cl.object_received` | The first gossip delivery of a message ID, at the gossipsub validator callback and before decoding. |
| `eth.cl.object_processed` | Every validation attempt of a gossip delivery, and every revalidation of a block taken out of the pending block store. |
| `eth.cl.object_publication` | Every broadcast of a block or an envelope through the p2p service: a validator API submission, or the rebroadcast of an object that came out of a pending store. |
| `eth.cl.object_stage` | Block import, envelope import, the envelope data availability decision and every `engine_newPayload` call for an envelope. |

How the contract maps onto this node:

- Validation runs inline in the gossipsub validator callback, so `submitted` is `not_applicable` and `admission` is `not_applicable` on every attempt.
- A block whose parent block or parent payload is unknown, and an envelope whose block is unknown, close as `deferred` with `unknown_parent` when the pending store keeps them. A pending store that has no room closes the attempt as `dropped` with `queue_full`.
- A pending block is validated again when its parent arrives, which is a new attempt on the same receipt with decode points `not_applicable`. A pending envelope is imported without another validation, so its stages point at the deferred attempt.
- A duplicate closes as `ignored` with `duplicate`, any other ignore as `ignored` with `other`. A validation whose context ran out closes as `error` with `timeout`.
- The publication role is `originator` only when the submitted block has the root of a block this node built, or the envelope the slot, execution block hash, beacon block root and builder index of one it built. Any other submission is `api_submission` and a rebroadcast is `republication`, both with an unknown origin.
- A publish that returns without error is `accepted`, which does not prove that a peer was sent the message. Gossipsub reports no recipient count, so `accepted_zero_recipients` is never used. It also returns without error when it skips a message it already delivered, and reports that to nobody for a local publish, so `duplicate_suppressed` is never used either.
- `gossip_id` is the Altair message ID of consensus-specs v1.7.0-beta.4, the 20 bytes in hex.
- The execution stage reports the status the engine returned, `VALID`, `INVALID`, `INVALID_BLOCK_HASH`, `SYNCING` or `ACCEPTED`, read before the node folds the last two into one error. A call that gets no status is `error` with `timeout` or `rpc_error`.
- A stage carries the receipt and attempt of the delivery that led to it. Work the node started itself has `not_applicable` references, and work whose delivery is not known has `not_exposed`.
- Blocks report import only. Data availability and execution stages belong to envelopes. An envelope older than the column retention period is not checked for availability and reports no such stage.
- A processing summary closes when the validation returns. One still open two slots after it started closes as `pending` with cause `expired`, the validation is not interrupted and its later stages keep the attempt reference. A broadcast runs under a two slot context, so a publication closes at its return.
- The family needs the Gloas fork at genesis. On any other network it logs a warning and exports nothing.

Known gaps:

- Receipts cover gossip only. Blocks and envelopes that arrive by RPC, through initial sync or through the REST API have no receipt and no attempt, their stages carry `not_exposed` references.
- `signed_envelope_root` is never computed. A block rejected before its root is computed has `beacon_block_root` `not_exposed`.
- A publication has no message ID when it failed, when gossipsub skipped its validation as already delivered, or when the topic has no validator.
- The node tracks 4096 message IDs over 64 slots. Past that a delivery gets no receipt event for the next 64 slots, and its attempt has no receipt reference. Its stages still carry the attempt.
- A pending object is linked to its delivery through a table of 1024 entries, and an accepted message to its subscriber through one of 256. An evicted entry leaves the later stages with `not_exposed` references.
- References of the two families share the process ID, the `cl` ones start with `cl-`.

## Exporter health

These counters are on the beacon node's Prometheus endpoint and follow the contract's [exporter health](https://github.com/ethDreamer/pq-measurement-spec/blob/main/spec/exporter-health.md) rules. Every series of the enabled events exists at zero from startup.

| Metric | Unit and meaning | Name in the contract |
| --- | --- | --- |
| `telemetry_events_generated_total{event}` | Records. Counted once when the record is built, before the queue. A record that is sent again is not counted again. | `pq_measurement_generated_total{event}` |
| `telemetry_events_dropped_total{event,reason}` | Records this node gave up on, each counted once. Reasons: `queue_full`, `shutdown`, `export_rejected` (the collector rejected it in a partial response), `export_failed` (it was in a failed call). | `pq_measurement_dropped_total{event,reason}` |
| `telemetry_export_errors_total` | Failed export calls. | `pq_measurement_export_errors_total` |
| `telemetry_events_exported_total{event}` | Records the collector acknowledged. Storage behind it is not confirmed. | `pq_measurement_export_unconfirmed_total{event}` |
| `telemetry_events_export_failed_total{event}` | Records in a failed call. The same records are in the dropped counter with `export_failed`, never add the two. | none |
| `telemetry_summary_evictions_total{family,kind}` | Retained state evicted before its event, not records. Kinds: `summary` (a held or deferred aggregate), `receipt` (first-receipt lookup), `redelivery` (a message delivered again after its lookup was evicted, which gets no events), `traffic` (windows), `waggle_progress` (a receive tracker created above the piece progress limit), `duty`, and for the `cl` family `receipt` (a delivery past the tracking limit) and `correlation` (a pending object's link to its delivery). | `pq_measurement_summary_evictions_total` |

One export call is one call of the SDK exporter with one batch, which goes out as one OTLP request. The exporter retries a request the collector did not answer inside that call, those attempts are not counted.

The collector's answer is read from the response itself on both transports, by a gRPC interceptor and by an HTTP round tripper, because the SDK returns a partial rejection as an error of an internal type. For a request of `N` records with `R` rejected:

- gRPC OK or HTTP 2xx with `0 <= R <= N` is an acknowledgement. `N - R` records count as exported and `R` as dropped with `export_rejected`. It is not a failed call, also when every record is rejected, and nothing is sent again. A message with `R = 0` changes nothing.
- A count outside the request, a body that cannot be decoded, an error status or a timeout is one failed call. Its records count as dropped with `export_failed`.
- A response names no records. When a rejected request held one event name the drops are counted under it, otherwise under `event="unknown"`, and so are the records it did acknowledge.

Events wait in a queue of 8192 and are exported in batches of at most 512, once a second. A full queue drops the new event, the caller never waits. A shutdown drains the queue for at most five seconds. The records of a failed call are not sent again, except for a context record, `pq.context` or `eth.cl.context`, which stays in the next batches with the same sequence number until a collector answers. It counts as dropped only if it is still unsent at shutdown. A context the collector rejected in a partial response is not sent again.
