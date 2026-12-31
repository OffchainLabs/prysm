package cltel

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

type Stage struct {
	r      *recorder
	name   string
	object Object
	link   *Link

	mu       sync.Mutex
	status   string
	statusAt time.Time
	done     bool
}

func stage(ctx context.Context, name string, o Object) *Stage {
	r := active.Load()
	if r == nil {
		return nil
	}
	return &Stage{r: r, name: name, object: o, link: linkFrom(ctx, o.Kind)}
}

func Import(ctx context.Context, o Object) *Stage {
	return stage(ctx, "import", o)
}

func DataAvailability(ctx context.Context, o Object) *Stage {
	return stage(ctx, "data_availability", o)
}

func Execution(ctx context.Context, o Object) *Stage {
	return stage(ctx, "execution", o)
}

func (s *Stage) Done(err error, invalid bool) {
	if s == nil {
		return
	}
	outcome, reason := failure(err, invalid)
	s.report(time.Now(), outcome, reason)
}

func (s *Stage) Fail(reason string) {
	if s != nil {
		s.report(time.Now(), "error", reason)
	}
}

type executionKey struct{}

func WithExecution(ctx context.Context, s *Stage) context.Context {
	if s == nil {
		return ctx
	}
	return context.WithValue(ctx, executionKey{}, s)
}

func ExecutionFrom(ctx context.Context) *Stage {
	s, _ := ctx.Value(executionKey{}).(*Stage)
	return s
}

func (s *Stage) Status(status string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.status, s.statusAt = status, time.Now()
	s.mu.Unlock()
}

func (s *Stage) Returned(err error, timeout bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	status, at := s.status, s.statusAt
	s.mu.Unlock()
	outcome, reason := "error", "rpc_error"
	switch status {
	case "VALID":
		outcome, reason = "valid", reasonNone
	case "INVALID":
		outcome, reason = "invalid", "invalid_object"
	case "INVALID_BLOCK_HASH":
		outcome, reason = "invalid", "invalid_block_hash"
	case "SYNCING":
		outcome, reason = "syncing", reasonNone
	case "ACCEPTED":
		outcome, reason = "accepted", reasonNone
	case "":
		at = time.Now()
		switch {
		case err == nil:
			return
		case timeout || errors.Is(err, context.DeadlineExceeded):
			reason = "timeout"
		case errors.Is(err, context.Canceled):
			outcome, reason = "cancelled", "cancelled"
		}
	default:
		reason = "other"
	}
	s.report(at, outcome, reason)
}

func (s *Stage) report(at time.Time, outcome, reason string) {
	s.mu.Lock()
	done := s.done
	s.done = true
	s.mu.Unlock()
	if done {
		return
	}
	r := s.r
	receipt, attempt := missing("not_exposed"), missing("not_exposed")
	topic, gossipID := "", ""
	switch l := s.link; {
	case l == nil:
	case l.local:
		receipt, attempt = missing("not_applicable"), missing("not_applicable")
	default:
		topic, gossipID = l.topic, l.gossipID
		attempt = r.em.Ref(l.attempt)
		if l.receipt != "" {
			receipt = r.em.Ref(l.receipt)
		}
	}
	r.emit("eth.cl.object_stage", at, errorType(outcome == "invalid" || outcome == "error", outcome, reason),
		r.ref("eth.cl.stage_id", r.nextID("stage")),
		attribute.String("eth.cl.object_kind", s.object.Kind),
		attribute.KeyValue{Key: "eth.cl.object", Value: s.object.value()},
		message(topic, gossipID),
		attribute.KeyValue{Key: "eth.cl.related_receipt", Value: receipt},
		attribute.KeyValue{Key: "eth.cl.related_attempt", Value: attempt},
		attribute.String("eth.cl.stage", s.name),
		r.point("eth.cl.observed", at),
		attribute.String("eth.cl.outcome", outcome),
		attribute.String("eth.cl.reason", reason),
	)
}
