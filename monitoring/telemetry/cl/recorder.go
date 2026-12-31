// Package cltel emits the cl event family of the eth.telemetry contract from the beacon node.
package cltel

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	"go.opentelemetry.io/otel/attribute"
)

const (
	InstrumentationRevision = "prysm-cl-telemetry/1"
	contextID               = "cl-ctx-1"

	KindBlock    = "beacon_block"
	KindEnvelope = "execution_payload_envelope"

	windowSlots      = 64
	observationLimit = 4096
	heldLimit        = 1024
	acceptedLimit    = 256
	builtLimit       = 128

	reasonNone = "none"

	maxWireInteger = 1<<53 - 1

	summaryTimeoutSlots = 2

	gossipIDRule = "consensus-specs v1.7.0-beta.4 specs/altair/p2p-interface.md message-id, 20 bytes as 0x hex"
)

type Context struct {
	GenesisValidatorsRoot [32]byte
	GenesisTime           time.Time
	SlotDuration          time.Duration
	ClientCommit          string
}

type recorder struct {
	em           *telemetry.Emitter
	genesis      time.Time
	slotDuration time.Duration
	family       string
	contextID    string
	window       uint64
	limit        int
	// Set on a vote profile only, see vote.go.
	kind          string
	slotsPerEpoch uint64
	positions     uint64
	work          chan job
	quit          chan struct{}
	done          chan struct{}
	// Held shared by every queue send, so a stop leaves nothing behind the worker's last drain.
	admit   sync.RWMutex
	stopped bool
	// Unix nanoseconds, queued work still unbuilt by then is counted as lost to the shutdown.
	stopBy atomic.Int64
	// Next subscription_seq by fork digest, guarded by the membership lock.
	streams map[string]int64

	mu           sync.Mutex
	observations map[string]*observation
	lastSlot     uint64
	// Receipts are withheld until this slot after tracking state was lost, a copy seen meanwhile may not be a first.
	incompleteUntil uint64
	held            *fifo[*Link]
	// Accepted gossip messages on their way from the validator to the subscriber.
	accepted *fifo[*Link]
	built    *fifo[struct{}]
	// Publish calls in flight, by the first byte of their payload.
	publishing map[*byte]*Publication
}

var active atomic.Pointer[recorder]

// One counter for every profile, their references share the process ID.
var ids atomic.Uint64

func Enabled() bool {
	return active.Load() != nil
}

func Start(em *telemetry.Emitter, c Context) {
	if !em.Enabled(telemetry.FamilyCL) {
		return
	}
	r := newRecorder(em, c, telemetry.FamilyCL, contextID, windowSlots, observationLimit)
	r.held = newFifo[*Link](heldLimit, "correlation")
	r.accepted = newFifo[*Link](acceptedLimit, "correlation")
	r.built = newFifo[struct{}](builtLimit, "")
	r.emitContext(c)
	active.Store(r)
}

func newRecorder(em *telemetry.Emitter, c Context, family, contextID string, window uint64, limit int) *recorder {
	return &recorder{
		em:           em,
		genesis:      c.GenesisTime,
		slotDuration: c.SlotDuration,
		family:       family,
		contextID:    contextID,
		window:       window,
		limit:        limit,
		observations: make(map[string]*observation),
		publishing:   make(map[*byte]*Publication),
	}
}

func Stop() {
	active.Store(nil)
}

func KindOfTopic(topic string) string {
	switch {
	case strings.Contains(topic, "/beacon_block/"):
		return KindBlock
	case strings.Contains(topic, "/execution_payload/"):
		return KindEnvelope
	}
	return ""
}

// The orbit recorder numbers its references on the same process ID, the prefix keeps the two apart.
func (r *recorder) nextID(prefix string) string {
	return "cl-" + prefix + "-" + strconv.FormatUint(ids.Add(1), 10)
}

func (r *recorder) emit(event string, at time.Time, errorType string, attrs ...attribute.KeyValue) {
	r.em.Emit(event, at, r.contextID, errorType, attrs...)
}

func (r *recorder) point(name string, t time.Time) attribute.KeyValue {
	return attribute.KeyValue{Key: attribute.Key(name), Value: r.em.Point(t)}
}

// A boundary that was not captured is reported with the reason, never as zero.
func (r *recorder) pointOr(name string, t time.Time, reason string) attribute.KeyValue {
	if t.IsZero() {
		return attribute.KeyValue{Key: attribute.Key(name), Value: missing(reason)}
	}
	return r.point(name, t)
}

func (r *recorder) ref(name, id string) attribute.KeyValue {
	return attribute.KeyValue{Key: attribute.Key(name), Value: r.em.Ref(id)}
}

func (r *recorder) refOr(name, id, reason string) attribute.KeyValue {
	if id == "" {
		return attribute.KeyValue{Key: attribute.Key(name), Value: missing(reason)}
	}
	return r.ref(name, id)
}

func (r *recorder) closed(at time.Time, cause string) attribute.KeyValue {
	return attribute.Map("eth.cl.closed", attribute.KeyValue{Key: "at", Value: r.em.Point(at)}, attribute.String("cause", cause))
}

// The slot on this node's own timeline, it never goes back.
func (r *recorder) slotAt(now time.Time) uint64 {
	slot := uint64(0)
	if since := now.Sub(r.genesis); since > 0 && r.slotDuration > 0 {
		slot = uint64(since / r.slotDuration)
	}
	if slot < r.lastSlot {
		return r.lastSlot
	}
	return slot
}

func missing(reason string) attribute.Value {
	return attribute.MapValue(attribute.String("missing", reason))
}

func hexBytes(b []byte) string {
	return "0x" + hex.EncodeToString(b)
}

func message(topic, gossipID string) attribute.KeyValue {
	if gossipID == "" {
		return attribute.KeyValue{Key: "eth.cl.message", Value: missing("not_exposed")}
	}
	return attribute.Map("eth.cl.message", attribute.String("topic", topic), attribute.String("gossip_id", hexBytes([]byte(gossipID))))
}

// Mirrors the error.type derivation of the contract's reference mapper.
func errorType(failed bool, outcome, reason string) string {
	if !failed {
		return ""
	}
	if reason != "" && reason != reasonNone {
		return reason
	}
	return outcome
}

func failure(err error, invalid bool) (string, string) {
	switch {
	case err == nil:
		return "success", reasonNone
	case invalid:
		return "error", "invalid_object"
	case errors.Is(err, context.Canceled):
		return "cancelled", "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "error", "timeout"
	}
	return "error", "other"
}

func hook(name, status, description string) attribute.KeyValue {
	return attribute.Map(name, attribute.String("status", status), attribute.String("description", description))
}

func coverage(kind string, hooks ...attribute.KeyValue) attribute.Value {
	return attribute.MapValue(
		attribute.String("object_kind", kind),
		attribute.Map("hooks", hooks...),
		attribute.String("receipt_after_decompression", "yes"),
		attribute.String("receipt_after_deduplication", "yes"),
		attribute.String("receipt_after_validation_queue", "yes"),
		attribute.Slice("receive_sources", attribute.StringValue("gossip")),
		attribute.Slice("publication_roles", attribute.StringValue(roleOriginator), attribute.StringValue(roleSubmission), attribute.StringValue(roleRepublication)),
	)
}

const (
	handoffHook = "The caller's handoff to beacon-chain/p2p Broadcast or BroadcastForEpoch, before SSZ and snappy encoding. Covered callers are the validator RPC submission of a signed object and the rebroadcast of an object held in a pending store. The role is originator only when the submitted block has the root of a block this process built, or the submitted envelope the slot, execution block hash, beacon block root and builder index of an envelope it built. Any other submission is api_submission. Other broadcast callers are not covered"
	resultHook  = "beacon-chain/p2p PublishToTopic. invoked is immediately before pubsub Topic.Publish and result.at is its return, which is synchronous. The library is go-libp2p-pubsub v0.19.0. A nil return is accepted at stage network and proves no transmission. The call reports no recipient count, so accepted_zero_recipients is never used. Gossipsub also returns nil when it skips a publish of a message it already delivered (validation.go L329 to L332) and when the message is delivered between validation and send (pubsub.go L1686 to L1689), and it hides both from raw tracers for a local publish (trace.go L141 to L150). Neither can be told from a send, so duplicate_suppressed is never used and such a call is reported as accepted. The message ID is read in the topic validator that gossipsub runs inside the call, it is not exposed when gossipsub skipped validation or the topic has no validator. The broadcast runs under a two slot context and the summary closes at its return. A failure before the call, which is an encoding or topic error or the wait for a topic peer running out as no_peers, is a local result with invoked not_reached"
	receiptHook = "beacon-chain/sync wrapAndReportValidation, the gossipsub topic validator callback, before the chain start and fork digest gates and before decoding. Gossipsub has already decompressed the payload once to compute the message ID, dropped copies it has seen and passed the message through its own validation queue. gossip_id is the 20 byte message-id of consensus-specs v1.7.0-beta.4 specs/altair/p2p-interface.md, SHA256(MESSAGE_DOMAIN_VALID_SNAPPY + uint_to_bytes(uint64(len(topic))) + topic + snappy_decompress(data))[:20] with the invalid snappy domain and the raw data otherwise, computed by beacon-chain/p2p MsgID and written as 0x hex. The topic encoding is ssz_snappy. Only gossip deliveries from other peers are covered. RPC by root and by range, the beacon API, initial sync and replay are not"
	stageless   = "Not applicable: on the split envelope profile a block carries no payload, data availability and execution results belong to the envelope"
)

func (r *recorder) emitContext(c Context) {
	blockHooks := []attribute.KeyValue{
		hook("handoff", "available", handoffHook),
		hook("network_result", "available", resultHook),
		hook("receipt", "available", receiptHook),
		hook("decode", "available", "beacon-chain/sync validateBeaconBlockPubSub around decodePubsubMessage, snappy and SSZ together. The wait for the lock that serializes block validation is before decode_started. A retry from the pending store is already decoded and reports not_applicable"),
		hook("validation", "available", "beacon-chain/sync validateBeaconBlockPubSub from the first check after decoding to its return, inline in the gossipsub validator callback. There is no application validation queue, so submitted and admission are not_applicable. The summary closes at that return. One still open two slots after the delivery, or after the start of a retry, is closed as pending with cause expired, the validation goes on and its later stages keep the attempt. Included are the seen and finalized gates, state fetches and slot processing for the verifying state, the bid checks, and the proposer signature and index checks. A block whose parent block or parent payload is unknown has its signature verified and is kept in the pending store, that attempt ends deferred with reason unknown_parent, a full store ends it dropped with queue_full. The pending store sweep runs validateBeaconBlock again once the parent is ready, that is a new attempt on the same receipt. Blocks that entered the pending store from an RPC response are not covered"),
		hook("import", "available", "beacon-chain/blockchain ReceiveBlock return, after the state transition, the fork choice insertion and the database write, with the fork choice lock released. Covered for gossip, pending store and validator RPC blocks. Errors are reported at that return. A block already imported or being imported by another caller reports nothing. Initial sync imports blocks in batches through ReceiveBlockBatch, which is not covered"),
		hook("payload_available", "not_applicable", stageless),
		hook("execution_validation", "not_applicable", stageless),
	}
	envelopeHooks := []attribute.KeyValue{
		hook("handoff", "available", handoffHook),
		hook("network_result", "available", resultHook),
		hook("receipt", "available", receiptHook),
		hook("decode", "available", "beacon-chain/sync validateExecutionPayloadEnvelope around decodePubsubMessage, snappy and SSZ together. The wait for the lock that serializes envelope validation is before decode_started"),
		hook("validation", "available", "beacon-chain/sync validateExecutionPayloadEnvelope from the first check after decoding to its return, inline in the gossipsub validator callback. There is no application validation queue, so submitted and admission are not_applicable. The summary closes at that return. One still open two slots after the delivery is closed as pending with cause expired, the validation goes on and its later stages keep the attempt. Included are the seen and finalized gates, the block lookup, the bid consistency checks and the builder signature check. An envelope whose block is unknown has its signature verified against the head state and is kept in the pending envelope store, that attempt ends deferred with reason unknown_parent, a full store ends it dropped with queue_full. When the block arrives the kept envelope is imported without another validation, so no new attempt is reported and its stages carry the deferred attempt"),
		hook("import", "available", "beacon-chain/blockchain ReceiveExecutionPayloadEnvelope, after the envelope is saved and its payload is inserted in fork choice, before the head update and the events. An optimistic import counts. Errors are reported at the return. Covered for gossip, pending store, by root and validator RPC envelopes. Initial sync batch import is not covered"),
		hook("payload_available", "available", "beacon-chain/blockchain ReceiveExecutionPayloadEnvelope, the return of the data column availability check. It runs beside the consensus checks and the engine call and waits for neither. A bid without blobs is decided at once, columns that arrive after the envelope are waited for inside the check. An envelope older than the column retention period is not checked and reports no result. The check is cancelled when the consensus checks fail first. Initial sync batch import decides availability elsewhere and is not covered"),
		hook("execution_validation", "available", "beacon-chain/execution NewPayload, when the engine_newPayload response is read and before SYNCING and ACCEPTED are folded into one error. A call that returns no status is reported from beacon-chain/blockchain callNewPayload. Every call is its own result, including the call made for a parent envelope during block processing. One engine endpoint, no hidden retries"),
	}
	r.emit("eth.cl.context", time.Now(), "", append(r.contextBase(c, InstrumentationRevision),
		attribute.Slice("eth.cl.coverage", coverage(KindBlock, blockHooks...), coverage(KindEnvelope, envelopeHooks...)),
		attribute.Map("eth.cl.limits",
			attribute.Int("dedup_slots", windowSlots),
			attribute.Int("max_tracked_receipts", observationLimit),
			attribute.Int("summary_timeout_slots", summaryTimeoutSlots),
		),
	)...)
}

func (r *recorder) contextBase(c Context, revision string) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.Map("eth.cl.chain",
			attribute.String("genesis_validators_root", hexBytes(c.GenesisValidatorsRoot[:])),
			attribute.Int64("genesis_time_unix_seconds", c.GenesisTime.Unix()),
			attribute.String("slot_duration_ns", strconv.FormatInt(c.SlotDuration.Nanoseconds(), 10)),
		),
		attribute.String("eth.cl.client_revision", "prysm@"+c.ClientCommit),
		attribute.String("eth.cl.instrumentation_revision", revision),
		attribute.String("eth.cl.protocol", "gossipsub"),
		attribute.String("eth.cl.protocol_variant", "control"),
		attribute.String("eth.cl.gossip_id_rule", gossipIDRule),
		attribute.String("eth.cl.deployment_ref", "deployment/"+r.em.NodeID()),
		attribute.Map("eth.cl.clock",
			attribute.String("source_process_id", r.em.ProcessID()),
			attribute.String("wall_resolution_ns", "1"),
			attribute.String("monotonic_resolution_ns", "1"),
			attribute.String("monotonic_origin", "process-start"),
		),
	}
}

func (r *recorder) observe(key string, now time.Time) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	slot := r.slotAt(now)
	if slot > r.lastSlot {
		r.lastSlot = slot
		for k, o := range r.observations {
			if slot >= o.first+r.window {
				delete(r.observations, k)
			}
		}
	}
	o := r.observations[key]
	switch {
	case o != nil && o.receipt != "":
		return o.receipt, false
	case o != nil:
		// A withheld receipt stays withheld for another window, this copy may not be a first either.
		o.first = slot
	case len(r.observations) >= r.limit:
		r.incompleteUntil = max(r.incompleteUntil, slot+r.window)
		telemetry.CountEvictions(r.family, "receipt", 1)
	case slot < r.incompleteUntil:
		r.observations[key] = &observation{first: slot}
	default:
		receipt := r.nextID("recv")
		r.observations[key] = &observation{receipt: receipt, first: slot}
		return receipt, true
	}
	return "", false
}

type fifo[V any] struct {
	limit int
	// The kind an eviction is counted under as measurement loss, empty for state whose loss costs nothing.
	loss  string
	items map[string]V
	order []string
}

func newFifo[V any](limit int, loss string) *fifo[V] {
	return &fifo[V]{limit: limit, loss: loss, items: make(map[string]V)}
}

func (f *fifo[V]) put(key string, v V) {
	if _, ok := f.items[key]; ok {
		f.items[key] = v
		return
	}
	for len(f.items) >= f.limit && len(f.order) > 0 {
		delete(f.items, f.order[0])
		f.order = f.order[1:]
		if f.loss != "" {
			telemetry.CountEvictions(telemetry.FamilyCL, f.loss, 1)
		}
	}
	f.items[key] = v
	f.order = append(f.order, key)
}

func (f *fifo[V]) get(key string) (V, bool) {
	v, ok := f.items[key]
	return v, ok
}

func (f *fifo[V]) remove(key string) {
	if _, ok := f.items[key]; ok {
		f.removeFunc(func(k string) bool { return k == key })
	}
}

func (f *fifo[V]) removeFunc(match func(string) bool) {
	f.order = slices.DeleteFunc(f.order, func(k string) bool {
		if !match(k) {
			return false
		}
		delete(f.items, k)
		return true
	})
}
