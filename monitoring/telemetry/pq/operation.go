package pqtel

import (
	"context"
	"slices"
	"sync"
	"time"

	otellog "go.opentelemetry.io/otel/log"
)

const (
	ReadyCommittee = "committee"
	ReadyProposal  = "proposal"
	ReadyReusable  = "reusable"

	readyIntermediate = "intermediate"
)

// Origin says where a proof came from, a local operation or a gossip message. The zero value is unknown.
type Origin struct {
	Operation string
	Topic     string
	GossipID  string
}

type Claims struct {
	InputSum       uint64
	InputUnique    uint64
	BaselineUnique uint64
	OutputUnique   uint64
	AddedUnique    uint64
}

type Result struct {
	ProofBytes int
	Err        error
	ReadyKind  string
	Claims     *Claims
	// The consumer stopped waiting, so the proof was never installed.
	Discarded bool
}

// Operation follows one backend call. Its methods accept a nil receiver.
type Operation struct {
	r        *recorder
	id       string
	identity []otellog.KeyValue

	mu       sync.Mutex
	started  time.Time
	finished time.Time
	bytes    int
	err      error
}

func (r *recorder) admit(id string, queued time.Time, identity []otellog.KeyValue) *Operation {
	o := &Operation{r: r, id: id, identity: append(identity, r.point("pq.queued", queued))}
	r.emit("pq.operation_admitted", queued, "", o.identity...)
	return o
}

// AdmitCommittee admits the committee proof of the aggregation duty in ctx, without a duty nothing is reported.
func AdmitCommittee(ctx context.Context, members, signatures int) *Operation {
	d := CommitteeDutyFrom(ctx)
	if d == nil || members == 0 {
		return nil
	}
	r := d.r
	id := r.nextID("prove")
	return r.admit(id, time.Now(), []otellog.KeyValue{
		r.ref("pq.operation", id),
		r.ref("pq.duty", d.id),
		otellog.Int("pq.duty_revision", 0),
		otellog.Map("pq.workload",
			otellog.String("kind", "committee"),
			otellog.String("purpose", "committee_duty"),
			count("vote_slot", d.schedule.Slot),
			count("committee_index", d.schedule.CommitteeIndex),
			count("committees_per_slot", d.schedule.CommitteesPerSlot),
			otellog.Int("committee_members", members),
			otellog.Int("signatures", signatures),
		),
	})
}

func (o *Operation) ID() string {
	if o == nil {
		return ""
	}
	return o.id
}

// Observe has the shape of a proof backend observer. It must not be taken from a nil operation, a nil observer is what tells the backend that nobody is measuring.
func (o *Operation) Observe(int, int, int) (func(), func(time.Time, int, error)) {
	return o.markStarted, o.markFinished
}

func (o *Operation) markStarted() {
	o.mu.Lock()
	o.started = time.Now()
	o.mu.Unlock()
}

func (o *Operation) markFinished(returned time.Time, proofBytes int, err error) {
	o.mu.Lock()
	o.finished, o.bytes, o.err = returned, proofBytes, err
	o.mu.Unlock()
}

// Complete is called once the result is installed for its consumer, or once it is known that it never will be.
func (o *Operation) Complete(res Result) {
	if o == nil {
		return
	}
	now := time.Now()
	o.complete(res, now, now)
}

func (o *Operation) complete(res Result, ready, terminal time.Time) {
	o.mu.Lock()
	started, finished, err := o.started, o.finished, o.err
	if res.ProofBytes == 0 {
		res.ProofBytes = o.bytes
	}
	o.mu.Unlock()
	r := o.r
	outcome, reason := "success", ReasonNone
	switch {
	case err != nil || res.Err != nil:
		outcome, reason = "failed", ReasonBackendError
	case res.Discarded:
		outcome, reason = "discarded_late", ReasonDeadline
	}
	attrs := append(slices.Clone(o.identity),
		r.pointOr("pq.started", started, "not_reached"),
		r.pointOr("pq.backend_finished", finished, "not_reached"),
		r.point("pq.terminal", terminal),
		otellog.String("pq.timing_scope", "backend"),
		otellog.String("pq.outcome", outcome),
		otellog.String("pq.reason", reason),
	)
	if outcome == "success" {
		attrs = append(attrs,
			r.point("pq.ready", ready),
			otellog.String("pq.ready_kind", res.ReadyKind),
			otellog.Int("pq.output_proof_bytes", res.ProofBytes),
		)
		if res.ReadyKind == ReadyProposal || res.ReadyKind == ReadyReusable {
			// The last call of a plan, its result is the prepared result.
			attrs = append(attrs, r.point("pq.plan_ready", ready))
		}
	} else {
		attrs = append(attrs, otellog.KeyValue{Key: "pq.ready", Value: missing("not_reached")})
		if res.ReadyKind == ReadyProposal || res.ReadyKind == ReadyReusable {
			// The plan ended without a prepared result, which is not the same as a call that was not the last.
			attrs = append(attrs, otellog.KeyValue{Key: "pq.plan_ready", Value: missing("not_reached")})
		}
	}
	if c := res.Claims; c != nil && outcome != "failed" {
		attrs = append(attrs, otellog.Map("pq.claims",
			count("input_sum", c.InputSum),
			count("input_unique", c.InputUnique),
			count("baseline_unique", c.BaselineUnique),
			count("output_unique", c.OutputUnique),
			count("added_unique", c.AddedUnique),
		))
	}
	r.emit("pq.operation_completed", terminal, errorType(outcome != "success", outcome, reason), attrs...)
}

type Merge struct {
	// Nil for a vote slot proof prepared for any later proposal.
	Duty      *ProposalDuty
	VoteSlots []uint64
	Sequence  string
	// The proof this merge may replace, it is not an input.
	Previous string
	// When the fixed inputs were submitted, now if zero.
	Queued time.Time
}

// Plan follows one merge request, which makes one backend call or several. Its methods accept a nil receiver.
type Plan struct {
	r      *recorder
	merge  Merge
	id     string
	slots  []otellog.Value
	queued time.Time

	mu    sync.Mutex
	calls []*Operation
}

// AdmitMerge fixes the plan of a merge, every backend call it makes is admitted as its own operation by Observe.
func AdmitMerge(m Merge) *Plan {
	r := active.Load()
	if r == nil {
		return nil
	}
	voteSlots := slices.Clone(m.VoteSlots)
	slices.Sort(voteSlots)
	voteSlots = slices.Compact(voteSlots)
	p := &Plan{r: r, merge: m, id: r.nextID("plan"), queued: m.Queued}
	for _, s := range voteSlots {
		p.slots = append(p.slots, otellog.Int64Value(int64(s))) // lint:ignore uintcast -- slots are far below 2^53
	}
	if p.queued.IsZero() {
		p.queued = time.Now()
	}
	return p
}

// Observe has the shape of a proof backend observer, it admits one operation for the backend call about to be made. It must not be taken from a nil plan.
func (p *Plan) Observe(children, signatures, messages int) (func(), func(time.Time, int, error)) {
	r := p.r
	p.mu.Lock()
	defer p.mu.Unlock()
	queued := p.queued
	if n := len(p.calls); n > 0 {
		// The earlier call fed this one, so its result was an intermediate proof that was ready when it returned.
		previous := p.calls[n-1]
		queued = time.Now()
		previous.complete(Result{ReadyKind: readyIntermediate}, previous.finishedAt(), queued)
	}
	r.mu.Lock()
	attempt, _ := r.sequences.get(p.merge.Sequence)
	attempt++
	r.sequences.put(p.merge.Sequence, attempt)
	r.mu.Unlock()

	id := r.nextID("merge")
	workload := []otellog.KeyValue{
		otellog.String("kind", "merge"),
		otellog.Slice("vote_slots", p.slots...),
		otellog.Int("input_proofs", children),
		otellog.Int("raw_signatures", signatures),
		otellog.Int("input_messages", max(messages, 1)),
		r.ref("sequence", p.merge.Sequence),
		otellog.Int("attempt_index", attempt),
		r.ref("plan", p.id),
		otellog.Int("plan_call_index", len(p.calls)+1),
	}
	if p.merge.Previous != "" {
		workload = append(workload, r.ref("previous_retained_result", p.merge.Previous))
	}
	identity := []otellog.KeyValue{r.ref("pq.operation", id)}
	if d := p.merge.Duty; d != nil {
		workload = append(workload, otellog.String("purpose", "proposal_preparation"), count("proposal_slot", d.slot))
		identity = append(identity, r.ref("pq.duty", d.id), otellog.Int("pq.duty_revision", 0))
	} else {
		workload = append(workload, otellog.String("purpose", "reusable_preparation"))
	}
	o := r.admit(id, queued, append(identity, otellog.Map("pq.workload", workload...)))
	p.calls = append(p.calls, o)
	return o.markStarted, o.markFinished
}

func (o *Operation) finishedAt() time.Time {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.finished
}

// ID is the operation of the last backend call, empty when the merge needed none.
func (p *Plan) ID() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.calls) == 0 {
		return ""
	}
	return p.calls[len(p.calls)-1].id
}

// Complete closes the last backend call once the prepared result is installed, or once it is known that it never will be.
func (p *Plan) Complete(res Result) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.calls) == 0 {
		return
	}
	p.calls[len(p.calls)-1].Complete(res)
}
