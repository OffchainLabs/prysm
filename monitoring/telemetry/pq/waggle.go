package pqtel

import (
	"context"
	"math"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	otellog "go.opentelemetry.io/otel/log"
)

const (
	transportWaggle    = "waggle"
	woofIdentityRule   = "woof-aggregate-id-v1"
	woofProgressFormat = "woof_all_64_v1"
	woofChunks         = 64
	pieceNotRetained   = int64(math.MaxUint32)
	progressLimit      = 4096
)

// Native dispositions of a WOOF publish that its error alone does not name.
const (
	WoofStale      = "stale"
	WoofShutdown   = "shutdown"
	WoofUnresolved = "unresolved"
)

type wagglePolicy struct {
	pushPhase    time.Duration
	requestDelay time.Duration
}

var declaredWaggle atomic.Pointer[wagglePolicy]

// DeclareWaggle is called before Start by a node whose aggregates travel over Waggle, the context then describes that transport.
func DeclareWaggle(pushPhase, requestDelay time.Duration) {
	declaredWaggle.Store(&wagglePolicy{pushPhase: pushPhase, requestDelay: requestDelay})
}

// Message names an aggregate by the native identity of its transport, HeaderRoot is set for a WOOF AggregateID.
type Message struct {
	Topic      string
	GossipID   string
	Slot       uint64
	Aggregator uint64
	HeaderRoot string
}

func WoofMessage(topic string, id *ethpb.AggregateID) Message {
	return Message{Topic: topic, Slot: uint64(id.Slot), Aggregator: uint64(id.AggregatorIndex), HeaderRoot: hexBytes(id.HeaderRoot)}
}

func (m Message) woof() bool {
	return m.HeaderRoot != ""
}

func (m Message) attr() otellog.KeyValue {
	if !m.woof() {
		return gossipMessage(m.Topic, m.GossipID)
	}
	return otellog.Map("pq.message",
		otellog.String("topic", m.Topic),
		otellog.String("transport", transportWaggle),
		count("slot", m.Slot),
		count("aggregator_index", m.Aggregator),
		otellog.String("woof_header_root", m.HeaderRoot),
	)
}

func (m Message) key() string {
	if !m.woof() {
		return m.Topic + "|" + m.GossipID
	}
	return m.Topic + "|" + m.HeaderRoot + "|" + strconv.FormatUint(m.Slot, 10) + "|" + strconv.FormatUint(m.Aggregator, 10)
}

// Tracker follows one receive tracker of the WOOF engine. The engine loop owns it, and its methods accept a nil receiver.
type Tracker struct {
	r      *recorder
	id     string
	msg    Message
	header time.Time
	first  time.Time
	ready  time.Time
	// Nil when the tracker was not selected for piece progress, or lost it.
	offsets *[woofChunks]int64
	closed  bool
}

func Track(topic string, id *ethpb.AggregateID) *Tracker {
	r := active.Load()
	if r == nil {
		return nil
	}
	t := &Tracker{r: r, id: r.nextID("track"), msg: WoofMessage(topic, id)}
	if r.progress.Add(1) > progressLimit {
		t.dropProgress()
		return t
	}
	t.offsets = new([woofChunks]int64)
	for i := range t.offsets {
		t.offsets[i] = pieceNotRetained
	}
	return t
}

func (t *Tracker) dropProgress() {
	t.offsets = nil
	t.r.progress.Add(-1)
	telemetry.CountEvictions(telemetry.FamilyPQ, "waggle_progress", 1)
}

func (t *Tracker) Header(at time.Time) {
	if t != nil && t.header.IsZero() {
		t.header = at
	}
}

// Retained is called at the first retention of a validated chunk, ready says the header and every chunk are now held.
func (t *Tracker) Retained(index int, at time.Time, ready bool) {
	if t == nil || t.closed {
		return
	}
	if t.first.IsZero() {
		t.first = at
	}
	if ready {
		t.ready = at
	}
	if t.offsets == nil {
		return
	}
	us := at.Sub(t.first).Microseconds()
	if index < 0 || index >= woofChunks || us < 0 || us >= pieceNotRetained {
		t.dropProgress()
		return
	}
	t.offsets[index] = us
}

func (t *Tracker) close() []otellog.KeyValue {
	t.closed = true
	if t.offsets == nil {
		return nil
	}
	offsets := make([]otellog.Value, woofChunks)
	for i, us := range t.offsets {
		offsets[i] = otellog.Int64Value(us)
	}
	t.offsets = nil
	t.r.progress.Add(-1)
	return []otellog.KeyValue{otellog.Map("pq.waggle_progress",
		otellog.String("format", woofProgressFormat),
		t.r.pointOr("header_ready", t.header, "not_reached"),
		t.r.pointOr("first_valid_piece", t.first, "not_reached"),
		otellog.Slice("piece_offsets_us", offsets...),
	)}
}

// Received is called once the complete signed aggregate is rebuilt, before its validation.
func (t *Tracker) Received(at time.Time) *Attempt {
	if t == nil || t.closed {
		return nil
	}
	r := t.r
	progress := t.close()
	id := r.nextID("recv")
	a := &Attempt{r: r, msg: t.msg, id: id, receiptID: id, status: statusNotDecoded, committeeMissing: "not_checked"}
	first, seen, forgotten := r.firstReceipt(t.msg.key(), id)
	if forgotten {
		return nil
	}
	if seen {
		a.receiptID = first
		return a
	}
	attrs := append([]otellog.KeyValue{
		t.msg.attr(),
		r.ref("pq.attempt", id),
		r.point("pq.received", at),
		r.ref("pq.tracking", t.id),
		r.pointOr("pq.reconstruction_ready", t.ready, "not_exposed"),
	}, progress...)
	r.emit("pq.aggregate_received", at, "", attrs...)
	return a
}

func (t *Tracker) incomplete(outcome, reason, errorType string) {
	if t == nil || t.closed {
		return
	}
	r, now := t.r, time.Now()
	attrs := append([]otellog.KeyValue{
		t.msg.attr(),
		r.ref("pq.tracking", t.id),
		r.point("pq.terminal", now),
		otellog.String("pq.outcome", outcome),
		otellog.String("pq.reason", reason),
		r.pointOr("pq.reconstruction_ready", t.ready, "not_reached"),
	}, t.close()...)
	r.emit("pq.aggregate_receive_incomplete", now, errorType, attrs...)
}

func (t *Tracker) Failed() {
	t.incomplete("failed", "assembly_error", "assembly_error")
}

func (t *Tracker) Expired() {
	t.incomplete("expired", "timeout", "timeout")
}

func (t *Tracker) Evicted() {
	t.incomplete("expired", "evicted", "evicted")
}

func (t *Tracker) Cancelled() {
	t.incomplete("cancelled", "cancelled", "")
}

// WoofPublished reports the publish call of the node's own aggregate to the WOOF engine, rawID is nil when no AggregateID was built.
func WoofPublished(ctx context.Context, p *Publish, signed *ethpb.SignedAggregateAttestationAndProofPQ, rawID []byte, native string) {
	if p == nil || signed.GetMessage().GetAggregate().GetData() == nil {
		return
	}
	pub := publication{
		message:  otellog.Map("pq.message", otellog.String("topic", p.Topic), otellog.String("transport", transportWaggle), otellog.String("missing", "not_created")),
		woof:     true,
		outcome:  "failed",
		stage:    "network",
		reason:   ReasonOther,
		dispatch: "not_reached",
		cause:    "resolved",
	}
	id := &ethpb.AggregateID{}
	known := len(rawID) > 0 && id.UnmarshalSSZ(rawID) == nil
	if known {
		pub.message = WoofMessage(p.Topic, id).attr()
	}
	switch {
	case p.Err == nil && known:
		// go-waggle takes each chunk on its topic loop and reports nothing about the peer queue.
		pub.outcome, pub.reason, pub.dispatch = "accepted", ReasonNone, "not_exposed"
	case native == WoofStale && known:
		pub.outcome, pub.reason = "suppressed", "stale"
	case native == WoofUnresolved && known:
		// The engine loop can still take a request whose caller stopped waiting.
		pub.outcome, pub.stage, pub.dispatch, pub.cause = "unknown", "", "not_exposed", "interrupted"
	case native == WoofShutdown:
		pub.reason = ReasonShutdown
	}
	p.report(ctx, signed, pub)
}

func (w *wagglePolicy) transport() otellog.KeyValue {
	return otellog.Map(transportWaggle,
		otellog.String("identity_rule", woofIdentityRule),
		otellog.Map("receipt",
			otellog.String("code_location", "beacon-chain/p2p/woof Engine.complete on the engine loop, after pq.ReconstructProof returned the proof and the signed aggregate was built from the held header, before the aggregate is handed to the goroutine that validates it. Pieces are snappy decoded and SSZ decoded when their message arrives. The engine keeps one tracker per AggregateID until its tracking window ends and refuses to track it again after that, so one tracker completes at most once"),
			otellog.String("decompression", "before"),
			otellog.String("deduplication", "before"),
		),
		otellog.Map("incomplete_receive",
			otellog.String("coverage", "observed"),
			otellog.String("code_location", "beacon-chain/p2p/woof on the engine loop. Engine.tick removes a tracker whose tracking window ended, which is expired with timeout. Engine.holdHeader removes the other trackers of the same slot and aggregator, and Engine.reference and Engine.peerUnsubscribed remove a headerless tracker no peer refers to, all of them expired with evicted. Engine.complete reports a proof that fails reconstruction as failed with assembly_error. Engine.publish replaces a headerless tracker with the node's own aggregate, which is cancelled. A rejected piece or header and a request that timed out leave the tracker open. Trackers still open when the engine closes are not reported"),
		),
		otellog.Map("publish",
			otellog.String("code_location", "beacon-chain/p2p broadcastAggregatePQ around woof Engine.Publish. handoff is the entry of broadcastAggregatePQ, invoked is immediately before Engine.Publish and result.at is its return. Publish builds the header and the AggregateID, then the engine loop inserts the origin tracker with all 64 chunks and runs the push or announce policy of the configuration on it. A nil return is accepted. ErrAlreadyTracked means the engine already holds the header of that aggregate and did nothing, it is suppressed with stale. ErrClosed is failed with shutdown. A caller context that ends while the request waits for the engine loop is unknown, the loop can still take it. The engine reports no recipient count"),
			otellog.String("acceptance", "origin_admission"),
			otellog.String("origin_dispatch", "Not exposed: the engine hands each chunk and announcement to go-waggle Topic.SendMessage, which passes it to the topic loop of go-waggle and returns nothing. The peer queue behind it is not observed, so an accepted or unknown publication carries not_exposed and any other not_reached"),
		),
		otellog.Map("reconstruction",
			otellog.String("coverage", "observed"),
			otellog.String("code_location", "beacon-chain/p2p/woof Engine.addChunk, at the retention of the last missing chunk, before that chunk is pushed and before the proof is rebuilt"),
			otellog.String("condition", "The validated signed header and all 64 validated proof chunks are held"),
		),
		otellog.Map("piece_progress",
			otellog.String("coverage", "observed"),
			otellog.String("code_location", "beacon-chain/p2p/woof Engine.receiveFirstPiece for header_ready, after the header was validated and held, and Engine.addChunk for the first retention of each chunk index"),
			otellog.String("sampling_policy", "Every receive tracker is selected when it is created, up to "+strconv.Itoa(progressLimit)+" open trackers at once. A tracker created above that limit reports its outcome without a vector and is counted in telemetry_summary_evictions_total with kind waggle_progress. Trackers of the node's own aggregates are not receive trackers"),
			otellog.String("format", woofProgressFormat),
		),
		otellog.Map("dissemination_policy",
			otellog.Int64("push_phase_ms", w.pushPhase.Milliseconds()),
			otellog.Int64("request_delay_ms", w.requestDelay.Milliseconds()),
		),
	)
}
