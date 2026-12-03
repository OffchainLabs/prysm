package cltel

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	otellog "go.opentelemetry.io/otel/log"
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
	role      string
	reference string
	topic     string
	data      []byte
	// The ID gossipsub gave the message, nil when the topic validator did not run for it.
	gossipID []byte
	handoff  time.Time
	invoked  time.Time
	returned time.Time
	claimed  atomic.Bool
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

// Single use, a context can outlive the one publish it marks.
func Claim(ctx context.Context, topic string) *Publication {
	p, _ := ctx.Value(publicationKey{}).(*Publication)
	if p == nil {
		return nil
	}
	suffix := "/beacon_block"
	if p.object.Kind == KindEnvelope {
		suffix = "/execution_payload"
	}
	if !strings.HasSuffix(topic, suffix) || !p.claimed.CompareAndSwap(false, true) {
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

func (p *Publication) Encoded(topic string) {
	if p != nil {
		p.topic = topic
	}
}

func (p *Publication) Before(topic string, data []byte) {
	if p == nil || p.topic != topic || !p.invoked.IsZero() {
		return
	}
	p.data = data
	if len(data) > 0 {
		p.r.mu.Lock()
		p.r.publishing[&data[0]] = p
		p.r.mu.Unlock()
	}
	p.invoked = time.Now()
}

func (p *Publication) After() {
	if p == nil || p.invoked.IsZero() || !p.returned.IsZero() {
		return
	}
	p.returned = time.Now()
	if len(p.data) > 0 {
		p.r.mu.Lock()
		delete(p.r.publishing, &p.data[0])
		p.r.mu.Unlock()
	}
}

// Gossipsub runs the topic validator inside the publish call with the payload that was passed in, which ties the message ID to that call.
func PublishValidated(data []byte, gossipID string) {
	r := active.Load()
	if r == nil || len(data) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.publishing[&data[0]]; ok {
		p.gossipID = []byte(gossipID)
	}
}

func (p *Publication) Done(ctx context.Context, err error, subscribed bool) {
	if p == nil {
		return
	}
	r := p.r
	now := time.Now()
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
	// A subscribed topic's validator runs for every publish gossipsub does not drop as already seen.
	case p.gossipID == nil && subscribed:
		outcome, reason = "duplicate_suppressed", "duplicate"
	}
	origin := otellog.Map("eth.cl.origin", otellog.String("basis", "unknown"))
	if p.role == roleOriginator {
		origin = otellog.Map("eth.cl.origin", otellog.String("basis", "local_duty"), otellog.String("reference", p.reference))
	}
	r.emit("eth.cl.object_publication", now, errorType(outcome == "failed", outcome, reason),
		r.ref("eth.cl.publication", r.nextID("pub")),
		otellog.String("eth.cl.object_kind", p.object.Kind),
		otellog.KeyValue{Key: "eth.cl.object", Value: p.object.value()},
		message(p.topic, string(p.gossipID)),
		otellog.String("eth.cl.role", p.role),
		origin,
		r.point("eth.cl.handoff", p.handoff),
		r.pointOr("eth.cl.invoked", p.invoked, "not_reached"),
		otellog.Map("eth.cl.result",
			otellog.String("outcome", outcome),
			otellog.String("stage", stage),
			otellog.KeyValue{Key: "at", Value: r.em.Point(at)},
			otellog.String("reason", reason),
		),
		r.closed(now, "resolved"),
	)
}
