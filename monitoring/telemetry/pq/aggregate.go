package pqtel

import (
	"context"
	"errors"
	"strconv"
	"time"
	"weak"

	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	otellog "go.opentelemetry.io/otel/log"
)

const (
	statusDecoded    = "decoded"
	statusMalformed  = "malformed"
	statusNotDecoded = "not_decoded"

	maxExportedBits = 2048
)

type voteMeta struct {
	slot           uint64
	committeeIndex int
	dataRoot       []byte
	signers        uint64
	bitLength      uint64
	bits           string
	sszBytes       int
	proofBytes     int
}

func newVoteMeta(signed *ethpb.SignedAggregateAttestationAndProofPQ) voteMeta {
	att := signed.Message.Aggregate
	m := voteMeta{
		slot:           uint64(att.Data.Slot),
		committeeIndex: -1,
		signers:        att.AggregationBits.Count(),
		bitLength:      att.AggregationBits.Len(),
		sszBytes:       signed.SizeSSZ(),
		proofBytes:     len(signed.Message.Proof),
	}
	if indices := att.CommitteeBits.BitIndices(); len(indices) == 1 {
		m.committeeIndex = indices[0]
	}
	if root, err := att.Data.HashTreeRoot(); err == nil {
		m.dataRoot = root[:]
	}
	if m.bitLength <= maxExportedBits {
		m.bits = hexBytes(att.AggregationBits)
	}
	return m
}

func (m voteMeta) vote(committee otellog.Value) otellog.KeyValue {
	index := otellog.KeyValue{Key: "committee_index", Value: missing("invalid_committee_bits")}
	if m.committeeIndex >= 0 {
		index = otellog.Int("committee_index", m.committeeIndex)
	}
	root := otellog.KeyValue{Key: "attestation_data_root", Value: missing("not_exposed")}
	if m.dataRoot != nil {
		root = otellog.String("attestation_data_root", hexBytes(m.dataRoot))
	}
	bits := otellog.Map("aggregation_bits", count("bit_length", m.bitLength), otellog.String("missing", "limit_exceeded"))
	if m.bits != "" {
		bits = otellog.Map("aggregation_bits", count("bit_length", m.bitLength), otellog.String("ssz", m.bits))
	}
	return otellog.Map("pq.vote",
		count("slot", m.slot),
		index,
		root,
		count("signers", m.signers),
		bits,
		otellog.KeyValue{Key: "committee", Value: committee},
	)
}

func (m voteMeta) sizes(woof bool, compressed int) otellog.KeyValue {
	payload := otellog.KeyValue{Key: "compressed_payload_bytes", Value: missing("not_exposed")}
	if woof {
		// A WOOF aggregate never exists as one encoded payload, only its header and chunks do.
		return otellog.Map("pq.sizes", otellog.KeyValue{Key: "ssz_bytes", Value: missing("not_exposed")}, payload, otellog.Int("proof_bytes", m.proofBytes))
	}
	if compressed > 0 {
		payload = otellog.Int("compressed_payload_bytes", compressed)
	}
	return otellog.Map("pq.sizes", otellog.Int("ssz_bytes", m.sszBytes), payload, otellog.Int("proof_bytes", m.proofBytes))
}

// Attempt follows one validation attempt of a received aggregate until its summary is emitted. Its methods accept a nil receiver.
type Attempt struct {
	r          *recorder
	msg        Message
	id         string
	receiptID  string
	compressed int
	// The pending queue is the only queue an aggregate is handed to, set when the attempt reached it.
	submitted        time.Time
	admitted         time.Time
	started          time.Time
	finished         time.Time
	status           string
	meta             voteMeta
	committeeMembers int
	committeeMissing string
	reason           string
	outcome          string
	stage            string
	verify           time.Duration
	refused          bool
	covered          bool
	verified         bool
	ended            bool
}

func aggregateKey(signed *ethpb.SignedAggregateAttestationAndProofPQ) any {
	return weak.Make(signed)
}

// Receive is called at the entry of the gossip validator, before the message is decoded.
func Receive(topic string, gossipID []byte, compressed int) *Attempt {
	r := active.Load()
	// A context that declares Waggle has no gossipsub transport to resolve the message against.
	if r == nil || r.waggle != nil {
		return nil
	}
	now := time.Now()
	id := r.nextID("recv")
	a := &Attempt{
		r: r, msg: Message{Topic: topic, GossipID: hexBytes(gossipID)}, id: id, receiptID: id, compressed: compressed,
		status: statusNotDecoded, committeeMissing: "not_checked",
	}
	// Gossipsub delivers a message again once it has aged out of its seen cache. That is a new attempt on the first receipt, not a second receipt.
	first, seen, forgotten := r.firstReceipt(a.msg.key(), id)
	if forgotten {
		return nil
	}
	if seen {
		a.receiptID = first
		return a
	}
	r.emit("pq.aggregate_received", now, "", a.message(), r.ref("pq.attempt", id), r.point("pq.received", now))
	return a
}

func (r *recorder) firstReceipt(key, id string) (first string, seen, forgotten bool) {
	r.mu.Lock()
	first, seen = r.receipts.get(key)
	forgotten = !seen && r.forgotten.has(key)
	if !seen && !forgotten {
		r.receipts.put(key, id)
	}
	r.mu.Unlock()
	if forgotten {
		// Its first receipt was sent and then forgotten, another one would count the delivery twice.
		telemetry.CountEvictions(telemetry.FamilyPQ, "redelivery", 1)
	}
	return first, seen, forgotten
}

func (a *Attempt) message() otellog.KeyValue {
	return a.msg.attr()
}

func (a *Attempt) Malformed() {
	if a != nil {
		a.status = statusMalformed
	}
}

func (a *Attempt) Decoded(signed *ethpb.SignedAggregateAttestationAndProofPQ) {
	if a != nil {
		a.status = statusDecoded
		a.meta = newVoteMeta(signed)
	}
}

func (a *Attempt) Note(reason string) {
	if a != nil {
		a.reason = reason
	}
}

func (a *Attempt) Covered() {
	if a != nil {
		a.covered = true
		a.reason = ReasonAlreadyCovered
	}
}

func (a *Attempt) BackendUnavailable() {
	if a != nil {
		a.outcome = "error"
		a.reason = ReasonBackendError
	}
}

func (a *Attempt) Committee(members int) {
	if a != nil {
		a.committeeMembers = members
		a.committeeMissing = ""
	}
}

func (a *Attempt) MissingState() {
	if a != nil {
		a.committeeMissing = "missing_state"
		a.reason = ReasonMissingState
	}
}

func (a *Attempt) Started() {
	if a != nil {
		a.started = time.Now()
	}
}

func (a *Attempt) Finished() {
	if a != nil {
		a.finished = time.Now()
	}
}

func (a *Attempt) ProofVerified(d time.Duration) {
	if a != nil {
		a.verified = true
		a.verify = d
	}
}

func (a *Attempt) Rejected() {
	if a == nil {
		return
	}
	reason := a.reason
	if a.status == statusMalformed {
		reason = ReasonDecodeError
	} else if reason == "" {
		reason = ReasonInvalid
	}
	a.end(time.Now(), "rejected", "not_applicable", reason, "", missing("not_reached"))
}

func (a *Attempt) Ignored() {
	if a == nil {
		return
	}
	outcome, reason := "ignored", a.reason
	if a.outcome != "" {
		outcome = a.outcome
	}
	if reason == "" {
		reason = ReasonOther
	}
	a.end(time.Now(), outcome, "not_applicable", reason, "", missing("not_reached"))
}

// Expired ends an attempt whose rejection the gossip validator turned into an ignore, because the validation ran out of time.
func (a *Attempt) Expired() {
	if a == nil {
		return
	}
	a.end(time.Now(), "cancelled", "not_applicable", ReasonDeadline, "", missing("not_reached"))
}

// Origin names the received message of the attempt as the source of its proof.
func (a *Attempt) Origin() Origin {
	if a == nil {
		return Origin{}
	}
	return Origin{Message: a.msg}
}

// Park keeps the receipt for the attempt that will reprocess the aggregate. It is called before the aggregate enters the pending queue, so a reprocessing that starts at once still finds it.
func (a *Attempt) Park(signed *ethpb.SignedAggregateAttestationAndProofPQ) {
	if a == nil {
		return
	}
	a.submitted = time.Now()
	a.r.mu.Lock()
	a.r.deferred.put(aggregateKey(signed), a)
	a.r.mu.Unlock()
}

// Parked ends the attempt of an aggregate that the pending queue took in, or did not.
func (a *Attempt) Parked(signed *ethpb.SignedAggregateAttestationAndProofPQ, admitted, full bool) {
	if a == nil {
		return
	}
	now := time.Now()
	if admitted {
		a.admitted = now
		a.end(now, "deferred", "not_applicable", ReasonMissingState, "", missing("not_reached"))
		return
	}
	a.r.mu.Lock()
	a.r.deferred.take(aggregateKey(signed))
	a.r.mu.Unlock()
	if full {
		a.admitted, a.refused = now, true
		a.end(now, "not_reached", "not_applicable", ReasonNone, "", missing("not_reached"))
		return
	}
	// The queue already holds the aggregate, which is a decision on the message and not a refusal for lack of room.
	a.submitted, a.stage = time.Time{}, "queue"
	a.end(now, "ignored", "not_applicable", ReasonDuplicate, "", missing("not_reached"))
}

// Resume starts the attempt that reprocesses a deferred aggregate, it shares the receipt of the first one.
func Resume(signed *ethpb.SignedAggregateAttestationAndProofPQ) *Attempt {
	r := active.Load()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	first, ok := r.deferred.take(aggregateKey(signed))
	r.mu.Unlock()
	if !ok {
		return nil
	}
	return &Attempt{
		r: r, msg: first.msg, id: r.nextID("retry"), receiptID: first.receiptID,
		compressed: first.compressed, status: statusDecoded, meta: first.meta, committeeMissing: "not_checked",
	}
}

// Hold keeps an accepted attempt until the subscriber inserts the aggregate into the pool.
func (a *Attempt) Hold(signed *ethpb.SignedAggregateAttestationAndProofPQ) {
	if a == nil {
		return
	}
	a.r.mu.Lock()
	a.r.held.put(aggregateKey(signed), a)
	a.r.mu.Unlock()
}

func Held(signed *ethpb.SignedAggregateAttestationAndProofPQ) *Attempt {
	r := active.Load()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	a, _ := r.held.take(aggregateKey(signed))
	return a
}

func (a *Attempt) Pooled(inserted bool, err error) {
	if a == nil {
		return
	}
	now := time.Now()
	switch {
	case err != nil:
		a.end(now, "accepted", "error", ReasonNone, ReasonPoolError, missing("not_reached"))
	case inserted:
		a.end(now, "accepted", "inserted", ReasonNone, "", a.r.em.Point(now))
	default:
		a.end(now, "accepted", "already_available", ReasonNone, ReasonAlreadyCovered, missing("not_applicable"))
	}
}

func (a *Attempt) end(now time.Time, outcome, pool, reason, poolReason string, usable otellog.Value) {
	if a.ended {
		return
	}
	a.ended = true
	stage := "precheck"
	switch {
	case a.stage != "":
		stage = a.stage
	case a.status == statusMalformed:
		stage = "decode"
	case !a.started.IsZero():
		stage = "validation"
	}
	admission := otellog.MapValue(otellog.String("outcome", "not_applicable"))
	failure := ""
	switch {
	case a.refused:
		admission = otellog.MapValue(otellog.String("outcome", "rejected"), otellog.KeyValue{Key: "at", Value: a.r.em.Point(a.admitted)}, otellog.String("reason", ReasonQueueFull))
		failure = ReasonQueueFull
	case !a.admitted.IsZero():
		admission = otellog.MapValue(otellog.String("outcome", "accepted"), otellog.KeyValue{Key: "at", Value: a.r.em.Point(a.admitted)})
	}
	switch {
	case pool == "error":
		failure = errorType(true, pool, poolReason)
	case outcome == "rejected" || outcome == "error" || outcome == "dropped":
		failure = errorType(true, outcome, reason)
	}
	attrs := []otellog.KeyValue{
		a.message(),
		a.r.ref("pq.attempt", a.id),
		a.r.ref("pq.receipt_attempt", a.receiptID),
		a.r.pointOr("pq.submitted", a.submitted, "not_applicable"),
		{Key: "pq.admission", Value: admission},
		a.r.pointOr("pq.started", a.started, "not_reached"),
		a.r.pointOr("pq.finished", a.finished, "not_reached"),
		{Key: "pq.usable", Value: usable},
		otellog.String("pq.outcome", outcome),
		otellog.String("pq.pool_outcome", pool),
		otellog.String("pq.reason", reason),
		otellog.String("pq.metadata_status", a.status),
		a.r.closed(now),
	}
	if outcome != "not_reached" {
		attrs = append(attrs, otellog.String("pq.decision_stage", stage))
	}
	if poolReason != "" {
		attrs = append(attrs, otellog.String("pq.pool_reason", poolReason))
	}
	if a.status == statusDecoded {
		committee := missing(a.committeeMissing)
		if a.committeeMissing == "" {
			// The target state has no root at hand, hashing it for telemetry is not allowed.
			committee = otellog.MapValue(otellog.Int("members", a.committeeMembers), otellog.KeyValue{Key: "state_root", Value: missing("not_exposed")})
		}
		attrs = append(attrs, a.meta.vote(committee), a.meta.sizes(a.msg.woof(), a.compressed))
	}
	if a.verified {
		attrs = append(attrs,
			otellog.String("pq.proof_verify_ns", strconv.FormatInt(a.verify.Nanoseconds(), 10)),
			otellog.String("pq.proof_verify_scope", "caller"),
		)
	}
	a.r.emit("pq.aggregate_processed", now, failure, attrs...)
}

type attemptKey struct{}

func WithAttempt(ctx context.Context, a *Attempt) context.Context {
	if a == nil {
		return ctx
	}
	return context.WithValue(ctx, attemptKey{}, a)
}

func AttemptFrom(ctx context.Context) *Attempt {
	a, _ := ctx.Value(attemptKey{}).(*Attempt)
	return a
}

// Publish carries the boundaries of one libp2p publish call from the p2p service back to its caller.
type Publish struct {
	r     *recorder
	Topic string
	Data  []byte
	// The ID gossipsub gave the message, nil when the publish call never got that far.
	GossipID  []byte
	Peers     int
	Handoff   time.Time
	Requested time.Time
	Returned  time.Time
	Err       error
}

type publishKey struct{}

func WithPublish(ctx context.Context) (context.Context, *Publish) {
	r := active.Load()
	if r == nil {
		return ctx, nil
	}
	p := &Publish{r: r, Handoff: time.Now()}
	return context.WithValue(ctx, publishKey{}, p), p
}

func PublishFrom(ctx context.Context) *Publish {
	p, _ := ctx.Value(publishKey{}).(*Publish)
	return p
}

func (p *Publish) Before(topic string, data []byte, peers int) {
	if p == nil {
		return
	}
	p.Topic, p.Data, p.Peers = topic, data, peers
	if len(data) > 0 {
		p.r.mu.Lock()
		p.r.publishing[&data[0]] = p
		p.r.mu.Unlock()
	}
	p.Requested = time.Now()
}

func (p *Publish) After(err error) {
	if p == nil {
		return
	}
	p.Returned = time.Now()
	p.Err = err
	if len(p.Data) > 0 {
		p.r.mu.Lock()
		delete(p.r.publishing, &p.Data[0])
		p.r.mu.Unlock()
	}
}

// PublishValidated is called by the gossip validator for a message this node is publishing. Gossipsub runs it inside the publish call with the payload that was passed in, which ties the message ID to that call.
func PublishValidated(data []byte, gossipID string) {
	r := active.Load()
	if r == nil || len(data) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.publishing[&data[0]]; ok {
		p.GossipID = []byte(gossipID)
	}
}

func AggregatePublished(ctx context.Context, p *Publish, signed *ethpb.SignedAggregateAttestationAndProofPQ) {
	if p == nil || signed.GetMessage().GetAggregate().GetData() == nil {
		return
	}
	stage, timeout := "network", "timeout"
	if p.Requested.IsZero() {
		// The only wait before the publish call is the one for a topic peer.
		stage, timeout = "local", "no_peers"
	}
	outcome, reason := "accepted", ReasonNone
	switch {
	case p.Err != nil && errors.Is(ctx.Err(), context.Canceled):
		outcome, reason = "cancelled", "cancelled"
	case p.Err != nil && ctx.Err() != nil:
		outcome, reason = "failed", timeout
	case p.Err != nil:
		outcome, reason = "failed", ReasonOther
	case stage == "local" || p.GossipID == nil:
		return
	case p.Peers == 0:
		reason = ReasonZeroRecipients
	}
	message := otellog.Map("pq.message", otellog.String("topic", p.Topic), otellog.String("transport", transportGossipsub), otellog.String("missing", "not_created"))
	if p.GossipID != nil {
		message = gossipMessage(p.Topic, hexBytes(p.GossipID))
	}
	// Gossipsub hands the message to its peer queues on its own loop, which this path does not observe.
	dispatch := "not_exposed"
	if outcome != "accepted" {
		dispatch = "not_reached"
	}
	p.report(ctx, signed, publication{message: message, outcome: outcome, stage: stage, reason: reason, dispatch: dispatch, cause: "resolved"})
}

type publication struct {
	message otellog.KeyValue
	woof    bool
	outcome string
	// Empty for an outcome that has no completion point.
	stage    string
	reason   string
	dispatch string
	cause    string
}

func (p *Publish) report(ctx context.Context, signed *ethpb.SignedAggregateAttestationAndProofPQ, pub publication) {
	r := p.r
	now := time.Now()
	id := r.nextID("pub")
	meta := newVoteMeta(signed)
	result := otellog.Map("pq.result", otellog.String("outcome", pub.outcome))
	if pub.stage != "" {
		result = otellog.Map("pq.result",
			otellog.String("outcome", pub.outcome),
			otellog.String("stage", pub.stage),
			otellog.KeyValue{Key: "at", Value: r.em.Point(p.Returned)},
			otellog.String("reason", pub.reason),
		)
	}
	attrs := []otellog.KeyValue{
		pub.message,
		r.ref("pq.publication", id),
		r.point("pq.handoff", p.Handoff),
		r.pointOr("pq.invoked", p.Requested, "not_reached"),
		{Key: "pq.origin_dispatch", Value: missing(pub.dispatch)},
		result,
		otellog.Map("pq.closed", otellog.KeyValue{Key: "at", Value: r.em.Point(now)}, otellog.String("cause", pub.cause)),
		otellog.String("pq.metadata_status", statusDecoded),
		// The committee was consulted by the caller that verified the aggregate, not on the publish path.
		meta.vote(missing("not_exposed")),
		meta.sizes(pub.woof, len(p.Data)),
	}
	link, _ := ctx.Value(publishLinkKey{}).(PublishLink)
	if link.Operation != "" {
		attrs = append(attrs, r.ref("pq.operation", link.Operation))
	}
	if d := link.Duty; d != nil {
		attrs = append(attrs, r.ref("pq.duty", d.id), otellog.Int("pq.duty_revision", 0))
		d.published(id, p.Requested, pub.outcome)
	}
	r.emit("pq.aggregate_publication", now, errorType(pub.outcome == "failed", pub.outcome, pub.reason), attrs...)
}
