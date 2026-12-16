# Telemetry events

The beacon node can export measurement events as OpenTelemetry log records, following the
[eth.telemetry 0.6 contract](https://github.com/ethDreamer/pq-measurement-spec). Four profiles are defined: `cl` for signed beacon blocks and signed execution payload envelopes, `orbit` for proposer packing and block attestation signature verification, `cl-attestation` for sampled individual attestations and `cl-ptc` for sampled PTC votes. The `pq` aggregation profile is not implemented and is rejected at startup.

## Enabling

```sh
export OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=http://otel-collector:4317
export OTEL_EXPORTER_OTLP_LOGS_PROTOCOL=grpc
export OTEL_RESOURCE_ATTRIBUTES=eth.node.id=prysm-geth-1
export OTEL_SERVICE_NAME=prysm-bn
beacon-chain --telemetry-events=cl,orbit,cl-attestation ...
```

- `--telemetry-events` takes a comma-separated list without spaces. An empty value, an unknown family or a repeated flag stops the node at startup.
- `eth.node.id` is required. `service.name` defaults to `prysm-bn`. `service.instance.id` is a UUID generated at every start and cannot be configured.
- The exporter is the OpenTelemetry Go logs SDK v0.19.0 with `otlploggrpc` and `otlploghttp`. The protocol is `grpc` unless `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL` or `OTEL_EXPORTER_OTLP_PROTOCOL` says `http/protobuf`.
- Endpoint, headers, compression (`gzip` or `none`), timeout and certificates come from the standard `OTEL_EXPORTER_OTLP_LOGS_*` variables, or the general `OTEL_EXPORTER_OTLP_*` ones. They are checked at startup and a value that cannot be used stops the node. A CA certificate and a client certificate with its key are applied over both protocols.
- `--telemetry-attestation-slots` and `--telemetry-ptc-slots` limit the two vote profiles to the named slot positions of an epoch. Every slot is measured without them.
- The flag does not turn on tracing, log export or subnet subscriptions.
- The validator client emits nothing.

## Orbit events

The `orbit` profile has its own context and shares the process-wide `event_seq` with the other profiles. It needs the PQ fork scheduled, on any other network it logs a warning and exports nothing.

| Event | Where it is emitted |
| --- | --- |
| `eth.orbit.context` | Once, when the genesis time is known. Its `hooks` describe the three boundaries below, `signature_limits` is read from the chain config. |
| `eth.orbit.duty_scheduled` | The first block request for a slot that reaches the PQ block builder. |
| `eth.orbit.duty_completed` | The return of the block broadcast, or two slots after the slot start when no block was submitted, or shutdown. |
| `eth.orbit.proposal_attempt` | Every return of the PQ block builder, with the packing interval and counts of `pqpool.Pack`. |
| `eth.orbit.block_verification` | Every block import that can reach the attestation signature check, for gossip, pending store, by root, locally proposed and batch synced blocks. |

How the contract maps onto this node:

- The beacon node has no proposer scheduler. A duty is known at the first block request, `revision` is always 0 and signing is not observed. A duty whose block is never submitted closes as `unknown` with cause `expired`.
- `published_at` is the reading taken right before the gossipsub publish call. With `cl` on it is the `invoked` point of the linked `eth.cl.object_publication`.
- `eligible` counts the votes that passed the packer's filters and reached its orbit lookup. `scope` is `examined` when a signature budget or the attestation cap stopped the packer early, `snapshot` otherwise.
- `fresh_verifications` and `cache_hits` are exact. The cache is the LRU of verified attestation signatures that gossip validation also fills. `input_signatures` is known on a valid result only.
- A block that fails before the signature phase is `not_reached` with `early_gate`.

Fields that are always a missing value:

| Field | Value | Why |
| --- | --- | --- |
| `packing.attester_slashing.reserved` | `not_applicable` | The PQ builder packs no attester slashings and reserves nothing, `selected` is 0. |
| `packing.eligible` | `not_exposed` | Only on a failed or cancelled packer call. |
| `block_verification.input_signatures` | `not_exposed` | On an invalid, failed or unreached result, the count is taken from the loop that stopped. |
| `block_verification.cl_processing` | `not_applicable` | Locally proposed block, batch import, or `cl` is off. `not_exposed` for a path `cl` does not track. |
| `duty_completed.cl_publication` | `not_applicable` | `cl` is off. `not_exposed` when `cl` recorded no publication for the broadcast. |
| `duty_completed.block_root` | `not_exposed` | On an `unknown` closure, the signed block never reached this node. |
| `duty_completed.proposal_attempt` | `not_exposed` | The submitted root matches no block this node built. |

Not covered: the proposer's own state root pass and the beacon API broadcast validation, which run the same signature check, and builds or publications done by another node.

## CL events

The `cl` profile has its own context and shares the process-wide `event_seq` with the other profiles.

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
- References of all profiles share the process ID, the `cl` ones start with `cl-` and the `orbit` ones with `orbit-`.

## Exporter health

These counters are on the beacon node's Prometheus endpoint and follow the contract's [exporter health](https://github.com/ethDreamer/pq-measurement-spec/blob/main/spec/exporter-health.md) rules. Every series of the enabled events exists at zero from startup.

| Metric | Unit and meaning | Name in the contract |
| --- | --- | --- |
| `telemetry_events_generated_total{event}` | Records. Counted once when the record is built, before the queue. A record that is sent again is not counted again. | `pq_measurement_generated_total{event}` |
| `telemetry_events_dropped_total{event,reason}` | Records this node gave up on, each counted once. Reasons: `queue_full`, `shutdown`, `export_rejected` (the collector rejected it in a partial response), `export_failed` (it was in a failed call). | `pq_measurement_dropped_total{event,reason}` |
| `telemetry_export_errors_total` | Failed export calls. | `pq_measurement_export_errors_total` |
| `telemetry_events_exported_total{event}` | Records the collector acknowledged. Storage behind it is not confirmed. | `pq_measurement_export_unconfirmed_total{event}` |
| `telemetry_events_export_failed_total{event}` | Records in a failed call. The same records are in the dropped counter with `export_failed`, never add the two. | none |
| `telemetry_summary_evictions_total{family,kind}` | Retained state evicted before its event, not records. Kinds: `receipt` (a delivery past the tracking limit) and `correlation` (a pending object's link to its delivery). | `pq_measurement_summary_evictions_total` |

One export call is one call of the SDK exporter with one batch, which goes out as one OTLP request. The exporter retries a request the collector did not answer inside that call, those attempts are not counted.

The collector's answer is read from the response itself on both transports, by a gRPC interceptor and by an HTTP round tripper, because the SDK returns a partial rejection as an error of an internal type. For a request of `N` records with `R` rejected:

- gRPC OK or HTTP 2xx with `0 <= R <= N` is an acknowledgement. `N - R` records count as exported and `R` as dropped with `export_rejected`. It is not a failed call, also when every record is rejected, and nothing is sent again. A message with `R = 0` changes nothing.
- A count outside the request, a body that cannot be decoded, an error status or a timeout is one failed call. Its records count as dropped with `export_failed`.
- A response names no records. When a rejected request held one event name the drops are counted under it, otherwise under `event="unknown"`, and so are the records it did acknowledge.

Events wait in a queue of 8192 and are exported in batches of at most 512, once a second. A full queue drops the new event, the caller never waits. A shutdown drains the queue for at most five seconds. The records of a failed call are not sent again, except for a context record, `eth.cl.context` or `eth.orbit.context`, which stays in the next batches with the same sequence number until a collector answers. It counts as dropped only if it is still unsent at shutdown. A context the collector rejected in a partial response is not sent again.
