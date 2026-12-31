package cltel

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

const (
	roleOriginator    = "originator"
	roleSubmission    = "api_submission"
	roleRepublication = "republication"
)

func builtKey(o Object) string {
	if o.Kind == KindBlock {
		return o.heldKey()
	}
	// The execution block hash commits to the payload and its requests, the envelope root is never computed.
	return o.heldKey() + strconv.FormatUint(o.Slot, 10) + string(o.BlockHash[:])
}

func Built(o Object) {
	r := active.Load()
	if r == nil {
		return
	}
	r.mu.Lock()
	r.built.put(builtKey(o), struct{}{})
	r.mu.Unlock()
}

type Publication struct {
	r         *recorder
	object    Object
	vote      Vote
	role      string
	reference string
	handoff   time.Time
	timer     *time.Timer
	claimed   atomic.Bool

	// The expiry timer of a vote reads what the publish call writes.
	closed bool
	mu     sync.Mutex
	topic  string
	// The route the broadcaster picked, known before the vote is encoded.
	route string
	data  []byte
	// The ID gossipsub gave the message, nil when no topic validator ran for it.
	gossipID []byte
	invoked  time.Time
	returned time.Time
	id       string
}

type publicationKey struct{}

func Submitted(ctx context.Context, o Object) context.Context {
	r := active.Load()
	if r == nil {
		return ctx
	}
	p := &Publication{r: r, object: o, role: roleSubmission, handoff: time.Now()}
	r.mu.Lock()
	_, built := r.built.get(builtKey(o))
	r.mu.Unlock()
	if built {
		p.role = roleOriginator
		p.reference = "built/" + o.Kind + "/" + strconv.FormatUint(o.Slot, 10)
	}
	return context.WithValue(ctx, publicationKey{}, p)
}

func Republished(ctx context.Context, o Object) context.Context {
	r := active.Load()
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, publicationKey{}, &Publication{r: r, object: o, role: roleRepublication, handoff: time.Now()})
}

func (p *Publication) kind() string {
	if p.vote.kind != "" {
		return p.vote.kind
	}
	return p.object.Kind
}

// Single use, a context can outlive the one publish it marks.
func Claim(ctx context.Context, topic string) *Publication {
	p, _ := ctx.Value(publicationKey{}).(*Publication)
	if p == nil {
		return nil
	}
	match := strings.HasSuffix(topic, "/beacon_block")
	switch p.kind() {
	case KindEnvelope:
		match = strings.HasSuffix(topic, "/execution_payload")
	case KindPTC:
		match = strings.HasSuffix(topic, "/payload_attestation_message")
	case KindAttestation:
		match = strings.Contains(topic, "/beacon_attestation_")
	}
	if !match || !p.claimed.CompareAndSwap(false, true) {
		return nil
	}
	return p
}

func PublicationFrom(ctx context.Context) *Publication {
	p, _ := ctx.Value(publicationKey{}).(*Publication)
	if p == nil || !p.claimed.Load() {
		return nil
	}
	return p
}

// A handoff that no publish has claimed yet, for a caller that swaps the context before it publishes.
func Unclaimed(ctx context.Context) *Publication {
	p, _ := ctx.Value(publicationKey{}).(*Publication)
	if p == nil || p.claimed.Load() {
		return nil
	}
	return p
}

func PublicationRef(ctx context.Context) (string, time.Time) {
	p, _ := ctx.Value(publicationKey{}).(*Publication)
	if p == nil {
		return "", time.Time{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.id, p.invoked
}

func WithPublication(ctx context.Context, p *Publication) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, publicationKey{}, p)
}

func (p *Publication) Routed(topic string) {
	if p != nil {
		p.mu.Lock()
		p.route = topic
		p.mu.Unlock()
	}
}

func (p *Publication) Encoded(topic string) {
	if p != nil {
		p.mu.Lock()
		p.topic = topic
		p.mu.Unlock()
	}
}

func (p *Publication) Before(topic string, data []byte) {
	if p == nil {
		return
	}
	p.mu.Lock()
	skip := p.topic != topic || !p.invoked.IsZero()
	p.mu.Unlock()
	if skip {
		return
	}
	if len(data) > 0 {
		p.r.mu.Lock()
		p.r.publishing[&data[0]] = p
		p.r.mu.Unlock()
	}
	p.mu.Lock()
	p.data = data
	p.invoked = time.Now()
	p.mu.Unlock()
}

func (p *Publication) After() {
	if p == nil {
		return
	}
	p.mu.Lock()
	skip := p.invoked.IsZero() || !p.returned.IsZero()
	if !skip {
		p.returned = time.Now()
	}
	data := p.data
	p.mu.Unlock()
	if skip || len(data) == 0 {
		return
	}
	p.r.mu.Lock()
	delete(p.r.publishing, &data[0])
	p.r.mu.Unlock()
}

// Gossipsub runs the topic validator inside the publish call with the payload that was passed in, which ties the message ID to that call.
func PublishValidated(data []byte, gossipID string) {
	if len(data) == 0 {
		return
	}
	for _, r := range []*recorder{active.Load(), ptcVotes.Load(), attestationVotes.Load()} {
		if r == nil {
			continue
		}
		r.mu.Lock()
		p := r.publishing[&data[0]]
		r.mu.Unlock()
		if p != nil {
			p.mu.Lock()
			p.gossipID = []byte(gossipID)
			p.mu.Unlock()
			return
		}
	}
}

func (p *Publication) Done(ctx context.Context, err error) {
	if p == nil {
		return
	}
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	stage, at := "network", p.returned
	if p.invoked.IsZero() {
		stage, at = "local", now
	}
	outcome, reason := "accepted", reasonNone
	switch {
	case err != nil && p.topic == "":
		outcome, reason = "failed", "encode_error"
	case err != nil && errors.Is(ctx.Err(), context.Canceled):
		outcome, reason = "cancelled", "cancelled"
	case err != nil && ctx.Err() != nil && stage == "local":
		// The only wait before the publish call is the one for a topic peer.
		outcome, reason = "failed", "no_peers"
	case err != nil && ctx.Err() != nil:
		outcome, reason = "failed", "timeout"
	case err != nil:
		outcome, reason = "failed", "other"
	case stage == "local":
		return
	}
	p.close(now, at, stage, outcome, reason)
}

// A vote the broadcaster gives up on before encoding it.
func (p *Publication) Refused() {
	if p == nil || p.vote.kind == "" {
		return
	}
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.close(now, now, "local", "failed", "other")
}

// The broadcast goes on, its result is no longer reported.
func (p *Publication) expire() {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.close(now, time.Time{}, "", "pending", reasonNone)
}

func (p *Publication) close(now, at time.Time, stage, outcome, reason string) {
	if p.closed {
		return
	}
	p.closed = true
	if p.timer != nil {
		p.timer.Stop()
	}
	r := p.r
	p.id = r.nextID("pub")
	id, topic, gossipID, invoked := p.id, p.topic, string(p.gossipID), p.invoked
	route := topic
	if route == "" {
		route = p.route
	}
	result, cause := attribute.Map("eth.cl.result", attribute.String("outcome", outcome)), "expired"
	if stage != "" {
		cause = "resolved"
		result = attribute.Map("eth.cl.result",
			attribute.String("outcome", outcome),
			attribute.String("stage", stage),
			attribute.KeyValue{Key: "at", Value: r.em.Point(at)},
			attribute.String("reason", reason),
		)
	}
	origin := attribute.Map("eth.cl.origin", attribute.String("basis", "unknown"))
	if p.role == roleOriginator {
		origin = attribute.Map("eth.cl.origin", attribute.String("basis", "local_duty"), attribute.String("reference", p.reference))
	}
	r.submit("eth.cl.object_publication", func() {
		object := p.object.value()
		if p.vote.kind != "" {
			object = p.vote.value(route)
		}
		attrs := []attribute.KeyValue{
			r.ref("eth.cl.publication", id),
			attribute.String("eth.cl.object_kind", p.kind()),
			{Key: "eth.cl.object", Value: object},
			message(topic, gossipID),
			attribute.String("eth.cl.role", p.role),
			origin,
			r.point("eth.cl.handoff", p.handoff),
			r.pointOr("eth.cl.invoked", invoked, "not_reached"),
			result,
			r.closed(now, cause),
		}
		if p.vote.kind == KindAttestation {
			attrs = append(attrs, subnetOf(route))
		}
		r.emit("eth.cl.object_publication", now, errorType(outcome == "failed", outcome, reason), attrs...)
	})
}
