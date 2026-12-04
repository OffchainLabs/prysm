package cltel

import (
	"context"
	"encoding/binary"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	otellog "go.opentelemetry.io/otel/log"
)

type Object struct {
	Kind          string
	Slot          uint64
	ProposerIndex uint64
	BuilderIndex  uint64
	// The beacon block root, zero while it has not been computed.
	Root      [32]byte
	BlockHash [32]byte
}

func Block(slot primitives.Slot, proposer primitives.ValidatorIndex, root [32]byte) Object {
	return Object{Kind: KindBlock, Slot: uint64(slot), ProposerIndex: uint64(proposer), Root: root}
}

func Envelope(env interfaces.ROExecutionPayloadEnvelope) Object {
	// The accessors convert unchecked slices, so nothing is read for a recorder that is off.
	if !Enabled() {
		return Object{Kind: KindEnvelope}
	}
	return Object{Kind: KindEnvelope, Slot: uint64(env.Slot()), Root: env.BeaconBlockRoot(), BuilderIndex: uint64(env.BuilderIndex()), BlockHash: env.BlockHash()}
}

func (o Object) value() otellog.Value {
	// A claim the contract's integers cannot carry is reported as a gap, a peer can put any number in an unvalidated object.
	if o.Slot > maxWireInteger || o.ProposerIndex > maxWireInteger {
		return missing("not_exposed")
	}
	root := missing("not_exposed")
	if o.Root != [32]byte{} {
		root = otellog.StringValue(hexBytes(o.Root[:]))
	}
	slot := otellog.Int64("slot", int64(o.Slot)) // lint:ignore uintcast -- slots are far below 2^53
	if o.Kind == KindBlock {
		return otellog.MapValue(
			otellog.String("kind", KindBlock),
			slot,
			otellog.KeyValue{Key: "beacon_block_root", Value: root},
			otellog.Int64("proposer_index", int64(o.ProposerIndex)), // lint:ignore uintcast -- validator indices are far below 2^53
		)
	}
	return otellog.MapValue(
		otellog.String("kind", KindEnvelope),
		slot,
		otellog.KeyValue{Key: "beacon_block_root", Value: root},
		otellog.String("builder_index", strconv.FormatUint(o.BuilderIndex, 10)),
		otellog.String("execution_block_hash", hexBytes(o.BlockHash[:])),
		// Hashing the signed envelope only for telemetry is not worth a pass over the whole payload.
		otellog.KeyValue{Key: "signed_envelope_root", Value: missing("not_exposed")},
	)
}

func (o Object) heldKey() string {
	key := o.Kind + string(o.Root[:])
	if o.Kind == KindEnvelope {
		key += string(binary.LittleEndian.AppendUint64(nil, o.BuilderIndex))
	}
	return key
}

type observation struct {
	// Empty for a delivery whose receipt was withheld.
	receipt string
	first   uint64
}

type Link struct {
	kind     string
	receipt  string
	attempt  string
	topic    string
	gossipID string
	object   Object
	// Work this node started itself, which no receipt owns.
	local bool
}

type linkKey struct{}

func Local(ctx context.Context) context.Context {
	if !Enabled() {
		return ctx
	}
	return context.WithValue(ctx, linkKey{}, &Link{local: true})
}

func linkFrom(ctx context.Context, kind string) *Link {
	l, _ := ctx.Value(linkKey{}).(*Link)
	if l == nil || (!l.local && l.kind != kind) {
		return nil
	}
	return l
}

func Accepted(ctx context.Context, kind, topic, gossipID string) context.Context {
	r := active.Load()
	if r == nil || kind == "" {
		return ctx
	}
	key := kind + topic + gossipID
	r.mu.Lock()
	l, ok := r.accepted.get(key)
	r.accepted.remove(key)
	r.mu.Unlock()
	if !ok {
		return ctx
	}
	return context.WithValue(ctx, linkKey{}, l)
}

func Resume(ctx context.Context, o Object) context.Context {
	r := active.Load()
	if r == nil {
		return ctx
	}
	r.mu.Lock()
	l, ok := r.held.get(o.heldKey())
	r.held.remove(o.heldKey())
	r.mu.Unlock()
	if !ok {
		return ctx
	}
	return context.WithValue(ctx, linkKey{}, l)
}

func Released(o Object) {
	r := active.Load()
	if r == nil {
		return
	}
	r.mu.Lock()
	r.held.remove(o.heldKey())
	r.mu.Unlock()
}

func ReleasedAll(kind string) {
	r := active.Load()
	if r == nil {
		return
	}
	r.mu.Lock()
	r.held.removeFunc(func(key string) bool { return strings.HasPrefix(key, kind) })
	r.mu.Unlock()
}

const (
	notHeld = iota
	heldDeferred
	heldDropped
)

type Attempt struct {
	r        *recorder
	kind     string
	topic    string
	gossipID string
	receipt  string
	id       string
	object   *Object
	timer    *time.Timer

	// The expiry timer reads what the validation writes.
	mu                sync.Mutex
	decodeStarted     time.Time
	decodeFinished    time.Time
	validationStarted time.Time
	returned          time.Time

	held         int
	closed       bool
	decodeFailed bool
	duplicate    bool
	// Set for a retry from a pending store, which is already decoded.
	retry bool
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

func Receive(kind, topic, gossipID string) *Attempt {
	r := active.Load()
	if r == nil || kind == "" || gossipID == "" {
		return nil
	}
	now := time.Now()
	a := &Attempt{r: r, kind: kind, topic: topic, gossipID: gossipID, id: r.nextID("attempt")}
	a.timer = time.AfterFunc(summaryTimeoutSlots*r.slotDuration, a.expire)
	key := kind + topic + gossipID
	first := false
	r.mu.Lock()
	slot := r.slotAt(now)
	if slot > r.lastSlot {
		r.lastSlot = slot
		for k, o := range r.observations {
			if slot >= o.first+windowSlots {
				delete(r.observations, k)
			}
		}
	}
	o := r.observations[key]
	switch {
	case o != nil && o.receipt != "":
		a.receipt = o.receipt
	case o != nil:
		// A withheld receipt stays withheld for another window, this copy may not be a first either.
		o.first = slot
	case len(r.observations) >= observationLimit:
		r.incompleteUntil = max(r.incompleteUntil, slot+windowSlots)
		telemetry.CountEvictions(telemetry.FamilyCL, "receipt", 1)
	case slot < r.incompleteUntil:
		r.observations[key] = &observation{first: slot}
	default:
		a.receipt = r.nextID("recv")
		r.observations[key] = &observation{receipt: a.receipt, first: slot}
		first = true
	}
	r.mu.Unlock()
	if first {
		r.emit("eth.cl.object_received", now, "",
			r.ref("eth.cl.receipt", a.receipt),
			otellog.String("eth.cl.object_kind", kind),
			message(topic, gossipID),
			otellog.String("eth.cl.source", "gossip"),
			r.point("eth.cl.received", now),
		)
	}
	return a
}

func Retry(o Object) *Attempt {
	r := active.Load()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	l, ok := r.held.get(o.heldKey())
	r.mu.Unlock()
	if !ok {
		return nil
	}
	a := &Attempt{r: r, kind: l.kind, topic: l.topic, gossipID: l.gossipID, receipt: l.receipt, id: r.nextID("attempt"), object: &o, retry: true}
	a.timer = time.AfterFunc(summaryTimeoutSlots*r.slotDuration, a.expire)
	return a
}

func (a *Attempt) Linked(ctx context.Context) context.Context {
	if a == nil {
		return ctx
	}
	return context.WithValue(ctx, linkKey{}, &Link{kind: a.kind, receipt: a.receipt, attempt: a.id, topic: a.topic, gossipID: a.gossipID})
}

func (a *Attempt) DecodeStarted() {
	if a != nil {
		a.mu.Lock()
		a.decodeStarted = time.Now()
		a.mu.Unlock()
	}
}

func (a *Attempt) DecodeFinished(err error) {
	if a != nil {
		a.mu.Lock()
		a.decodeFinished = time.Now()
		a.decodeFailed = err != nil
		a.mu.Unlock()
	}
}

func (a *Attempt) Validating(o Object) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.object = &o
	if a.validationStarted.IsZero() {
		a.validationStarted = time.Now()
	}
}

func (a *Attempt) Root(root [32]byte) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.object != nil {
		a.object.Root = root
	}
}

func (a *Attempt) Duplicate() {
	if a != nil {
		a.mu.Lock()
		a.duplicate = true
		a.mu.Unlock()
	}
}

func (a *Attempt) Dropped() {
	if a != nil {
		a.mu.Lock()
		a.held = heldDropped
		a.mu.Unlock()
	}
}

func (a *Attempt) Deferred() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.object == nil {
		return
	}
	a.held = heldDeferred
	a.r.mu.Lock()
	a.r.held.put(a.object.heldKey(), a.link())
	a.r.mu.Unlock()
}

func (a *Attempt) Returned() {
	if a != nil {
		a.mu.Lock()
		a.returned = time.Now()
		a.mu.Unlock()
	}
}

func (a *Attempt) link() *Link {
	l := &Link{kind: a.kind, receipt: a.receipt, attempt: a.id, topic: a.topic, gossipID: a.gossipID}
	if a.object != nil {
		l.object = *a.object
	}
	return l
}

func (a *Attempt) End(outcome string, ctxErr error) {
	if a == nil {
		return
	}
	a.timer.Stop()
	a.mu.Lock()
	defer a.mu.Unlock()
	reason := reasonNone
	switch {
	case a.decodeFailed:
		outcome, reason = "decode_error", "decode_error"
	case outcome == "accepted" && a.object != nil:
	case outcome == "rejected":
		reason = "invalid"
	case a.held == heldDeferred:
		outcome, reason = "deferred", "unknown_parent"
	case a.held == heldDropped:
		outcome, reason = "dropped", "queue_full"
	case a.duplicate:
		outcome, reason = "ignored", "duplicate"
	case errors.Is(ctxErr, context.DeadlineExceeded):
		outcome, reason = "error", "timeout"
	case ctxErr != nil:
		outcome, reason = "cancelled", "cancelled"
	default:
		outcome, reason = "ignored", "other"
	}
	// The work that follows an acceptance keeps its attempt when the summary has expired.
	if outcome == "accepted" && !a.retry {
		a.r.mu.Lock()
		a.r.accepted.put(a.kind+a.topic+a.gossipID, a.link())
		a.r.mu.Unlock()
	}
	now := time.Now()
	finished := time.Time{}
	if !a.validationStarted.IsZero() {
		finished = a.returned
		if finished.IsZero() {
			finished = now
		}
	}
	a.close(now, finished, outcome, reason, "resolved")
}

// The validation is not interrupted, its stages are still reported and nothing else closes this attempt.
func (a *Attempt) expire() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.close(time.Now(), time.Time{}, "pending", reasonNone, "expired")
}

func (a *Attempt) close(now, finished time.Time, outcome, reason, cause string) {
	if a.closed {
		return
	}
	a.closed = true
	r := a.r
	object := otellog.KeyValue{Key: "eth.cl.object", Value: missing("not_exposed")}
	switch {
	case a.decodeFailed:
		object.Value = missing("not_decoded")
	case a.object != nil:
		object.Value = a.object.value()
	}
	unreached := "not_reached"
	if a.retry {
		unreached = "not_applicable"
	}
	gaps := []otellog.KeyValue{otellog.String("import", "not_reached")}
	if a.kind == KindBlock {
		gaps = append(gaps, otellog.String("data_availability", "not_applicable"), otellog.String("execution", "not_applicable"))
	} else {
		gaps = append(gaps, otellog.String("data_availability", "not_reached"), otellog.String("execution", "not_reached"))
	}
	failed := outcome == "rejected" || outcome == "error" || outcome == "dropped" || outcome == "decode_error"
	r.emit("eth.cl.object_processed", now, errorType(failed, outcome, reason),
		r.ref("eth.cl.attempt", a.id),
		r.refOr("eth.cl.receipt", a.receipt, "not_exposed"),
		otellog.String("eth.cl.object_kind", a.kind),
		object,
		message(a.topic, a.gossipID),
		r.pointOr("eth.cl.decode_started", a.decodeStarted, unreached),
		r.pointOr("eth.cl.decode_finished", a.decodeFinished, unreached),
		r.pointOr("eth.cl.validation_started", a.validationStarted, "not_reached"),
		r.pointOr("eth.cl.validation_finished", finished, "not_reached"),
		otellog.String("eth.cl.outcome", outcome),
		otellog.String("eth.cl.reason", reason),
		otellog.KeyValue{Key: "eth.cl.submitted", Value: missing("not_applicable")},
		otellog.Map("eth.cl.admission", otellog.String("outcome", "not_applicable")),
		r.closed(now, cause),
		otellog.Map("eth.cl.readiness_gaps", gaps...),
	)
}
