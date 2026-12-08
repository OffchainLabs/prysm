// Package pqtel emits the pq event family of the eth.telemetry contract from the beacon node.
package pqtel

import (
	"encoding/hex"
	"hash/maphash"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	otellog "go.opentelemetry.io/otel/log"
)

const (
	InstrumentationRevision = "prysm-pq-telemetry/4"

	transportGossipsub = "gossipsub"
	// The same text as the other clients, the rule is part of the key that joins a message across them.
	gossipIdentityRule = "ethereum-altair:sha256(domain4||topic_len_le_u64||topic||uncompressed_ssz)[0..20]"
	contextID          = "ctx-1"

	heldLimit      = 2048
	receiptLimit   = 8192
	forgottenLimit = 1 << 16
	sequenceLimit  = 512
	proposalLimit  = 64
)

const (
	ReasonNone           = "none"
	ReasonInvalid        = "invalid"
	ReasonDuplicate      = "duplicate"
	ReasonAlreadyCovered = "already_covered"
	ReasonMissingState   = "missing_state"
	ReasonNoInputs       = "no_inputs"
	ReasonDeadline       = "deadline"
	ReasonShutdown       = "shutdown"
	ReasonBackendError   = "backend_error"
	ReasonQueueFull      = "queue_full"
	ReasonOther          = "other"
	ReasonDecodeError    = "decode_error"
	ReasonEarlyGate      = "early_gate"
	ReasonPoolError      = "pool_error"
	ReasonZeroRecipients = "accepted_zero_recipients"
)

type Context struct {
	Network                string
	GenesisValidatorsRoot  [32]byte
	GenesisTime            time.Time
	SlotDuration           time.Duration
	ClientCommit           string
	ProverRevision         string
	EffectiveProverThreads int
}

type recorder struct {
	em        *telemetry.Emitter
	ids       atomic.Uint64
	mu        sync.Mutex
	held      *bounded[*Attempt]
	deferred  *bounded[*Attempt]
	sequences *bounded[int]
	// First receipts by topic and gossip ID, gossipsub forgets a message sooner than this does.
	receipts  *bounded[string]
	forgotten *fingerprints
	proposals map[uint64]*ProposalDuty
	// Publish calls in flight, by the first byte of their payload.
	publishing map[*byte]*Publish
	traffic    *traffic
	// Set when the aggregates of the node travel over Waggle and not gossipsub.
	waggle *wagglePolicy
	// Trackers that hold a piece progress vector.
	progress atomic.Int64
}

var active atomic.Pointer[recorder]

func Enabled() bool {
	return active.Load() != nil
}

func Start(em *telemetry.Emitter, c Context) {
	if !em.Enabled(telemetry.FamilyPQ) {
		return
	}
	r := &recorder{
		em:         em,
		held:       newBounded[*Attempt](heldLimit, "summary"),
		deferred:   newBounded[*Attempt](heldLimit, "summary"),
		sequences:  newBounded[int](sequenceLimit, ""),
		receipts:   newBounded[string](receiptLimit, "receipt"),
		forgotten:  newFingerprints(forgottenLimit),
		proposals:  make(map[uint64]*ProposalDuty),
		publishing: make(map[*byte]*Publish),
		waggle:     declaredWaggle.Load(),
	}
	r.receipts.evicted = func(key any) { r.forgotten.add(key.(string)) }
	r.emitContext(c)
	joinedTopics.Lock()
	r.traffic = newTraffic(r)
	active.Store(r)
	joinedTopics.Unlock()
	go r.traffic.run()
}

func Stop() {
	if r := active.Swap(nil); r != nil {
		r.traffic.stop()
	}
}

func (r *recorder) nextID(prefix string) string {
	return prefix + "-" + strconv.FormatUint(r.ids.Add(1), 10)
}

func (r *recorder) emit(event string, at time.Time, errorType string, attrs ...otellog.KeyValue) {
	r.em.Emit(event, at, contextID, errorType, attrs...)
}

func (r *recorder) point(name string, t time.Time) otellog.KeyValue {
	return otellog.KeyValue{Key: name, Value: r.em.Point(t)}
}

// A boundary that was not captured is reported with the reason, never as zero.
func (r *recorder) pointOr(name string, t time.Time, reason string) otellog.KeyValue {
	if t.IsZero() {
		return otellog.KeyValue{Key: name, Value: missing(reason)}
	}
	return r.point(name, t)
}

func (r *recorder) ref(name, id string) otellog.KeyValue {
	return otellog.KeyValue{Key: name, Value: r.em.Ref(id)}
}

func (r *recorder) closed(at time.Time) otellog.KeyValue {
	return otellog.Map("pq.closed", otellog.KeyValue{Key: "at", Value: r.em.Point(at)}, otellog.String("cause", "resolved"))
}

func missing(reason string) otellog.Value {
	return otellog.MapValue(otellog.String("missing", reason))
}

func unixNanos(t time.Time) string {
	return strconv.FormatInt(t.UnixNano(), 10)
}

func gossipMessage(topic, id string) otellog.KeyValue {
	return otellog.Map("pq.message", otellog.String("topic", topic), otellog.String("transport", transportGossipsub), otellog.String("gossip_message_id", id))
}

func hexBytes(b []byte) string {
	return "0x" + hex.EncodeToString(b)
}

func count(key string, v uint64) otellog.KeyValue {
	return otellog.Int64(key, int64(v)) // lint:ignore uintcast -- counts and slots are far below 2^53
}

// Mirrors the error.type derivation of the contract's reference mapper.
func errorType(failed bool, outcome, reason string) string {
	if !failed {
		return ""
	}
	if reason != "" && reason != ReasonNone {
		return reason
	}
	return outcome
}

func (r *recorder) emitContext(c Context) {
	var unavailable []otellog.Value
	attrs := []otellog.KeyValue{
		otellog.String("pq.network", c.Network),
		otellog.String("pq.genesis_root", hexBytes(c.GenesisValidatorsRoot[:])),
		otellog.String("pq.genesis_unix_ns", unixNanos(c.GenesisTime)),
		otellog.String("pq.slot_ns", strconv.FormatInt(c.SlotDuration.Nanoseconds(), 10)),
		otellog.String("pq.client_commit", c.ClientCommit),
		otellog.String("pq.hardware_ref", "deployment/"+r.em.NodeID()),
		otellog.String("pq.metrics_node_ref", r.em.NodeID()),
		otellog.String("pq.schedule_ref", "chain-config/"+c.Network),
		otellog.Map("pq.aggregate_transports", r.transport()),
		otellog.String("pq.instrumentation_revision", InstrumentationRevision),
		otellog.Map("pq.hooks",
			otellog.String("validation_start", "beacon-chain/sync validateAggregatedAtt entry, after "+r.validationPath()+" with no application validation queue, so submitted and admission are not_applicable. The one queue is the pending queue for an aggregate whose block is unknown: that attempt carries submitted at the handoff to it and admission at its answer, accepted ends the attempt as deferred and a full queue is a rejected admission. The reprocessing is a new attempt on the same receipt"),
			otellog.String("validation_finish", "beacon-chain/sync validateAggregatedAtt return"),
			otellog.String("usable", "pqpool.Pool.SaveAggregate return with a new entry, from the aggregate subscriber or the pending attestation queue"),
			otellog.String("backend_start", "beacon-chain/core/pq leanVM.aggregate, after the Go prover lock and immediately before leanpq.AggregateSignatures"),
			otellog.String("backend_finish", "beacon-chain/core/pq leanVM.aggregate, when leanpq.AggregateSignatures returns"),
			otellog.String("backend_scope", "One synchronous cgo call of leanpq.AggregateSignatures in leanvm.org/go, with the native conversion and internal waiting it does. Signature and claim conversion in Go and the Go prover lock are before started. A merge of more than 16 proofs makes several calls, each is its own operation of one plan. A merge of one proof makes no call and is reported as reuse. No prover queue counters are exposed, so no concurrency snapshot is sent"),
			otellog.String("caller_scope", "Not exposed: proving is synchronous on the calling goroutine and has no async adapter"),
			otellog.String("proof_verify_scope", "caller: elapsed in the proof verifier call inside pq.VerifyAggregateAndProof, which decodes the aggregate proof and verifies it with leanVM. The statement building and the aggregator XMSS signature check run before it and are not included, an attempt that ends in them has no value. Not CPU time"),
			otellog.String("validation_batching", "individual"),
			otellog.String("validation_batch", "Not applicable: every PQ aggregate is validated by its own verifier call"),
		),
	}
	if c.ProverRevision != "" {
		attrs = append(attrs, otellog.String("pq.prover_revision", c.ProverRevision))
	} else {
		unavailable = append(unavailable, otellog.StringValue("prover_revision"))
	}
	if c.EffectiveProverThreads > 0 {
		attrs = append(attrs, otellog.Int("pq.effective_prover_threads", c.EffectiveProverThreads))
	} else {
		unavailable = append(unavailable, otellog.StringValue("effective_prover_threads"))
	}
	unavailable = append(unavailable, otellog.StringValue("proof_parameters"))
	attrs = append(attrs, otellog.Slice("pq.unavailable", unavailable...))
	r.emit("pq.context", time.Now(), "", attrs...)
}

func (r *recorder) validationPath() string {
	if r.waggle != nil {
		return "the cheap gates. Validation runs on the goroutine that woof Engine.complete starts for each rebuilt aggregate,"
	}
	return "SSZ decoding and the cheap gates. Validation runs inline in the gossipsub validator callback"
}

func (r *recorder) transport() otellog.KeyValue {
	if r.waggle != nil {
		return r.waggle.transport()
	}
	return otellog.Map(transportGossipsub,
		otellog.String("identity_rule", gossipIdentityRule),
		otellog.Map("receipt",
			otellog.String("code_location", "beacon-chain/sync validateAggregateAndProof entry, the gossipsub topic validator callback. Gossipsub has already decompressed the payload once to compute the message ID, the application decodes snappy and SSZ again after the timestamp"),
			otellog.String("decompression", "before"),
			otellog.String("deduplication", "before"),
		),
		otellog.Map("incomplete_receive",
			otellog.String("coverage", "not_applicable"),
			otellog.String("code_location", "Not applicable: gossipsub delivers a complete payload or nothing, there is no tracking before delivery"),
		),
		otellog.Map("publish",
			otellog.String("code_location", "beacon-chain/p2p PublishToTopic, around pubsub Topic.Publish after the wait for a topic peer. handoff is the entry of p2p Broadcast, invoked is immediately before Topic.Publish and result.at is its return. A failure before the call, which is the wait for a topic peer running out or an encoding or topic error, is a local result with invoked not_reached. The library is go-libp2p-pubsub v0.19.0. A nil return is accepted, which means the call was accepted and proves no transmission. Gossipsub also returns nil when it skips a publish of a message it already delivered (validation.go L329 to L332) and when the message is delivered between validation and send (pubsub.go L1686 to L1689), and it hides both from raw tracers for a local publish (trace.go L141 to L150). Neither can be told from a send, so duplicate_suppressed is never used and such a call is reported as accepted. The message ID is the one gossipsub hands to the topic validator inside that call, it is recomputed with the same rule when gossipsub skipped validation or the topic has no validator"),
			otellog.String("acceptance", "unknown"),
			otellog.String("origin_dispatch", "Not exposed: gossipsub pushes the message to its peer queues on its own event loop, before or after Topic.Publish returns. The raw tracer sees each accepted push in SendRPC but it is not tied back to the publish call, so an accepted publication carries not_exposed and a failed or cancelled one not_reached"),
		),
	)
}

// bounded keeps retained telemetry state under a fixed size and evicts the oldest entry first.
type bounded[V any] struct {
	limit int
	// The kind an eviction is counted under as measurement loss, empty for state whose loss costs nothing.
	loss    string
	evicted func(key any)
	items   map[any]V
	order   []any
}

func newBounded[V any](limit int, loss string) *bounded[V] {
	return &bounded[V]{limit: limit, loss: loss, items: make(map[any]V)}
}

func (b *bounded[V]) put(key any, v V) {
	if _, ok := b.items[key]; ok {
		b.items[key] = v
		return
	}
	for len(b.items) >= b.limit && len(b.order) > 0 {
		oldest := b.order[0]
		b.order = b.order[1:]
		if _, ok := b.items[oldest]; ok {
			delete(b.items, oldest)
			if b.loss != "" {
				telemetry.CountEvictions(telemetry.FamilyPQ, b.loss, 1)
			}
			if b.evicted != nil {
				b.evicted(oldest)
			}
		}
	}
	b.items[key] = v
	b.order = append(b.order, key)
	// Taken keys stay in the order list, so it is compacted once they outnumber the live ones.
	if len(b.order) > 2*b.limit {
		live := make([]any, 0, len(b.items))
		for _, k := range b.order {
			if _, ok := b.items[k]; ok {
				live = append(live, k)
			}
		}
		b.order = live
	}
}

func (b *bounded[V]) get(key any) (V, bool) {
	v, ok := b.items[key]
	return v, ok
}

func (b *bounded[V]) take(key any) (V, bool) {
	v, ok := b.items[key]
	if ok {
		delete(b.items, key)
	}
	return v, ok
}

// Hashes of the first receipts that were forgotten, so a later delivery of one is not taken for a first.
type fingerprints struct {
	seed  maphash.Seed
	known map[uint64]struct{}
	ring  []uint64
	next  int
}

func newFingerprints(limit int) *fingerprints {
	return &fingerprints{seed: maphash.MakeSeed(), known: make(map[uint64]struct{}, limit), ring: make([]uint64, 0, limit)}
}

func (f *fingerprints) add(key string) {
	h := maphash.String(f.seed, key)
	if _, ok := f.known[h]; ok {
		return
	}
	if len(f.ring) < cap(f.ring) {
		f.ring = append(f.ring, h)
	} else {
		delete(f.known, f.ring[f.next])
		f.ring[f.next] = h
		f.next = (f.next + 1) % len(f.ring)
	}
	f.known[h] = struct{}{}
}

func (f *fingerprints) has(key string) bool {
	_, ok := f.known[maphash.String(f.seed, key)]
	return ok
}
