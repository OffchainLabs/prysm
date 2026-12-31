package orbittel

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"go.opentelemetry.io/otel/attribute"
)

type dutyKey struct {
	slot     uint64
	proposer uint64
}

type duty struct {
	id       string
	key      dutyKey
	timer    *time.Timer
	closed   bool
	last     string
	attempts map[[32]byte]string
}

func (r *recorder) dutyAttrs(d *duty) []attribute.KeyValue {
	return []attribute.KeyValue{
		r.ref("eth.orbit.duty", d.id),
		attribute.Int("eth.orbit.revision", 0),
		count("eth.orbit.slot", d.key.slot),
		count("eth.orbit.proposer_index", d.key.proposer),
	}
}

func (r *recorder) schedule(key dutyKey, now time.Time) *duty {
	start, err := slots.StartTime(r.genesis, primitives.Slot(key.slot))
	if err != nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if d := r.duties[key]; d != nil {
		return d
	}
	if len(r.order) >= dutyLimit {
		old := r.duties[r.order[0]]
		r.expire(old, now, "expired")
		delete(r.duties, old.key)
		r.order = r.order[1:]
	}
	d := &duty{id: r.nextID("duty"), key: key, attempts: make(map[[32]byte]string)}
	r.duties[key] = d
	r.order = append(r.order, key)
	deadline := start
	if now.After(deadline) {
		deadline = now
	}
	d.timer = time.AfterFunc(deadline.Add(dutyTimeoutSlots*r.slotDuration).Sub(now), func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.expire(d, time.Now(), "expired")
	})
	r.emit("eth.orbit.duty_scheduled", now, "", append(r.dutyAttrs(d),
		r.point("eth.orbit.known", now),
		attribute.String("eth.orbit.scheduled_publish_unix_ns", unixNanos(start)),
	)...)
	return d
}

// Called with the recorder lock held.
func (r *recorder) expire(d *duty, now time.Time, cause string) {
	if d.closed {
		return
	}
	d.closed = true
	d.timer.Stop()
	r.emit("eth.orbit.duty_completed", now, "", append(r.dutyAttrs(d),
		r.closed(now, cause),
		attribute.String("eth.orbit.outcome", "unknown"),
		attribute.String("eth.orbit.reason", reasonNone),
		r.refOr("eth.orbit.proposal_attempt", d.last, notReached),
		gap("eth.orbit.block_root", notExposed),
		gap("eth.orbit.cl_publication", notReached),
		gap("eth.orbit.published_at", notReached),
	)...)
}

func unixNanos(t time.Time) string {
	return strconv.FormatInt(max(t.UnixNano(), 0), 10)
}

type Publish struct {
	r       *recorder
	d       *duty
	invoked time.Time
}

type publishKey struct{}

// Nil for a block this node built nothing for, it has no duty here.
func Publishing(slot primitives.Slot, proposer primitives.ValidatorIndex) *Publish {
	r := active.Load()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.duties[dutyKey{slot: uint64(slot), proposer: uint64(proposer)}]
	if d == nil || d.closed {
		return nil
	}
	return &Publish{r: r, d: d}
}

func (p *Publish) Context(ctx context.Context) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, publishKey{}, p)
}

func PublishFrom(ctx context.Context) *Publish {
	p, _ := ctx.Value(publishKey{}).(*Publish)
	return p
}

func (p *Publish) Invoked() {
	if p != nil && p.invoked.IsZero() {
		p.invoked = time.Now()
	}
}

func (p *Publish) Done(err error, blockRoot [32]byte, clPublication string, clInvoked time.Time, clEnabled bool) {
	if p == nil {
		return
	}
	now := time.Now()
	r, d := p.r, p.d
	r.mu.Lock()
	defer r.mu.Unlock()
	if d.closed {
		return
	}
	d.closed = true
	d.timer.Stop()
	outcome, reason := "published", reasonNone
	invoked := p.invoked
	if clPublication != "" && !clInvoked.IsZero() {
		invoked = clInvoked
	}
	publishedAt := r.pointOr("eth.orbit.published_at", invoked, notExposed)
	if err != nil {
		outcome, reason = "failed", "publication"
		publishedAt = gap("eth.orbit.published_at", notReached)
	}
	clGap := notApplicable
	if clEnabled {
		clGap = notExposed
	}
	r.emit("eth.orbit.duty_completed", now, errorType(err != nil, outcome, reason), append(r.dutyAttrs(d),
		r.closed(now, "resolved"),
		attribute.String("eth.orbit.outcome", outcome),
		attribute.String("eth.orbit.reason", reason),
		r.refOr("eth.orbit.proposal_attempt", d.attempts[blockRoot], notExposed),
		root("eth.orbit.block_root", blockRoot),
		r.refOr("eth.orbit.cl_publication", clPublication, clGap),
		publishedAt,
	)...)
}

type PackCounts struct {
	Selected      uint64
	SelectedOrbit uint64
	EligibleCore  uint64
	EligibleOrbit uint64
	// A budget or group cap stopped the packer before it looked at every vote.
	Examined bool
}

type Attempt struct {
	r      *recorder
	d      *duty
	id     string
	key    dutyKey
	parent [32]byte

	candidate    [32]byte
	hasCandidate bool

	cut      time.Time
	finished time.Time
	packing  string
	counts   *PackCounts
}

type attemptKey struct{}

func Building(slot primitives.Slot, proposer primitives.ValidatorIndex, parent [32]byte) *Attempt {
	r := active.Load()
	if r == nil {
		return nil
	}
	key := dutyKey{slot: uint64(slot), proposer: uint64(proposer)}
	d := r.schedule(key, time.Now())
	if d == nil {
		return nil
	}
	return &Attempt{r: r, d: d, id: r.nextID("attempt"), key: key, parent: parent, packing: notReached}
}

func (a *Attempt) Packing(ctx context.Context) context.Context {
	if a == nil {
		return ctx
	}
	a.cut = time.Now()
	a.packing = "unknown"
	return context.WithValue(ctx, attemptKey{}, a)
}

func PackingFrom(ctx context.Context) *Attempt {
	a, _ := ctx.Value(attemptKey{}).(*Attempt)
	return a
}

func (a *Attempt) Counted(c PackCounts) {
	if a != nil {
		a.counts = &c
	}
}

func (a *Attempt) Packed(err error) {
	if a == nil {
		return
	}
	a.finished = time.Now()
	switch {
	case err == nil:
		a.packing = "completed"
	case errors.Is(err, context.Canceled):
		a.packing = "cancelled"
	default:
		a.packing = "failed"
	}
}

func (a *Attempt) Candidate(blockRoot [32]byte) {
	if a != nil {
		a.candidate, a.hasCandidate = blockRoot, true
	}
}

func (a *Attempt) Done(ctx context.Context, err error) {
	if a == nil {
		return
	}
	now := time.Now()
	r := a.r
	outcome, reason := "built", reasonNone
	switch {
	case err == nil:
	case errors.Is(ctx.Err(), context.Canceled):
		outcome, reason = "cancelled", "other"
	case ctx.Err() != nil:
		outcome, reason = "failed", "other"
	default:
		outcome, reason = "failed", "construction"
	}
	r.mu.Lock()
	a.d.last = a.id
	if a.hasCandidate && err == nil {
		a.d.attempts[a.candidate] = a.id
	}
	r.mu.Unlock()
	candidate := gap("eth.orbit.candidate_root", notReached)
	if a.hasCandidate {
		candidate = root("eth.orbit.candidate_root", a.candidate)
	}
	r.emit("eth.orbit.proposal_attempt", now, errorType(outcome == "failed", outcome, reason),
		r.ref("eth.orbit.attempt", a.id),
		attribute.Map("eth.orbit.duty", r.ref("duty", a.d.id), attribute.Int("revision", 0)),
		count("eth.orbit.slot", a.key.slot),
		count("eth.orbit.proposer_index", a.key.proposer),
		r.closed(now, "resolved"),
		attribute.String("eth.orbit.outcome", outcome),
		attribute.String("eth.orbit.reason", reason),
		candidate,
		a.packingValue(),
		root("eth.orbit.parent_root", a.parent),
	)
}

func (a *Attempt) packingValue() attribute.KeyValue {
	r := a.r
	phase := notExposed
	if a.packing == notReached {
		phase = notReached
	}
	eligible := attribute.Map("eligible", attribute.String("scope", phase), gap("core", phase), gap("orbit", phase))
	unselected := notReached
	if a.packing == "completed" {
		unselected = notExposed
	}
	selected := attribute.Map("selected", gap("core", unselected), gap("orbit", unselected))
	if c := a.counts; c != nil && a.packing == "completed" {
		scope := "snapshot"
		if c.Examined {
			scope = "examined"
		}
		eligible = attribute.Map("eligible", attribute.String("scope", scope), count("core", c.EligibleCore), count("orbit", c.EligibleOrbit))
		selected = attribute.Map("selected", count("core", c.Selected-c.SelectedOrbit), count("orbit", c.SelectedOrbit))
	}
	return attribute.Map("eth.orbit.packing",
		r.pointOr("selection_cut", a.cut, notReached),
		r.pointOr("started", a.cut, notReached),
		r.pointOr("finished", a.finished, phase),
		attribute.String("outcome", a.packing),
		eligible,
		selected,
		attribute.Map("attester_slashing", gap("reserved", notApplicable), attribute.Int("selected", 0)),
		count("ordinary_limit", r.limit),
	)
}
