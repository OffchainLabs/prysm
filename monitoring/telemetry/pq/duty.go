package pqtel

import (
	"bytes"
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	otellog "go.opentelemetry.io/otel/log"
)

type CommitteeSchedule struct {
	Slot              uint64
	CommitteeIndex    uint64
	Position          uint64
	Members           uint64
	CommitteesPerSlot uint64
	Collection        time.Time
	Broadcast         time.Time
}

// CommitteeDuty follows one local aggregation duty from its registration to its outcome. Its methods accept a nil receiver.
type CommitteeDuty struct {
	r        *recorder
	id       string
	schedule CommitteeSchedule

	mu          sync.Mutex
	closed      time.Time
	available   int
	selected    int
	publication string
	publishedAt time.Time
	// The proof of the duty, closed when the caller has installed it for the validator client.
	held       *Operation
	heldResult Result
	// What the precomputation ended with when it produced nothing, the duty may still be served another proof.
	unserved       string
	unservedReason string
	// The signer count of the aggregate the validator client signed, kept apart from the counts of the local precomputation.
	submitted      int
	signersKnown   bool
	submittedKnown bool
	sameVote       bool
	publishOK      bool
	done           bool
}

func ScheduleCommittee(s CommitteeSchedule) *CommitteeDuty {
	r := active.Load()
	if r == nil || s.Members == 0 || s.CommitteesPerSlot == 0 {
		return nil
	}
	now := time.Now()
	d := &CommitteeDuty{r: r, id: r.nextID("committee-" + strconv.FormatUint(s.Slot, 10)), schedule: s}
	r.emit("pq.duty_scheduled", now, "",
		r.ref("pq.duty", d.id),
		otellog.Int("pq.revision", 0),
		otellog.String("pq.kind", "committee"),
		count("pq.slot", s.Slot),
		r.point("pq.known", now),
		otellog.String("pq.collection_unix_ns", unixNanos(s.Collection)),
		otellog.String("pq.broadcast_unix_ns", unixNanos(s.Broadcast)),
		count("pq.aggregator_position", s.Position),
		count("pq.committee_index", s.CommitteeIndex),
		count("pq.committee_members", s.Members),
		count("pq.committees_per_slot", s.CommitteesPerSlot),
	)
	return d
}

func (d *CommitteeDuty) CollectionClosed() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.closed = time.Now()
	d.mu.Unlock()
}

func (d *CommitteeDuty) Signers(available, selected int) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.signersKnown, d.available, d.selected = true, available, selected
	d.mu.Unlock()
}

// Submitted is called with the aggregate the validator client signed, which can come from another position or node.
func (d *CommitteeDuty) Submitted(signers int, sameVote bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.submitted, d.submittedKnown, d.sameVote = signers, true, sameVote
	d.mu.Unlock()
}

func (d *CommitteeDuty) Hold(op *Operation, res Result) {
	if d == nil {
		op.Complete(res)
		return
	}
	d.mu.Lock()
	d.held, d.heldResult = op, res
	d.mu.Unlock()
}

// Installed is called once the precomputed aggregate can be fetched, which is when its proof is ready.
func (d *CommitteeDuty) Installed() {
	if d == nil {
		return
	}
	d.mu.Lock()
	op, res := d.held, d.heldResult
	d.held = nil
	d.mu.Unlock()
	op.Complete(res)
}

// Unserved notes that the precomputation produced no aggregate. The validator client can still publish one from another position or node, so the duty stays open.
func (d *CommitteeDuty) Unserved(outcome, reason string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.unserved, d.unservedReason = outcome, reason
	d.mu.Unlock()
}

// Expire is called when the node forgets the duty. A duty that produced nothing and was never published ends with that, any other stays unfinished.
func (d *CommitteeDuty) Expire() {
	if d == nil {
		return
	}
	d.mu.Lock()
	outcome, reason := d.unserved, d.unservedReason
	d.mu.Unlock()
	if outcome != "" {
		d.Complete(outcome, reason)
	}
}

func (d *CommitteeDuty) published(publication string, at time.Time, ok bool) {
	d.mu.Lock()
	d.publication, d.publishedAt, d.publishOK = publication, at, ok
	d.mu.Unlock()
}

// Broadcast closes the duty after the broadcast call returned, the publish result decides the outcome.
func (d *CommitteeDuty) Broadcast(err error) {
	if d == nil {
		return
	}
	d.mu.Lock()
	observed, ok := d.publication != "", d.publishOK
	d.mu.Unlock()
	switch {
	case err != nil || (observed && !ok):
		d.Complete("failed", ReasonOther)
	case observed:
		d.Complete("published", ReasonNone)
	}
}

func (d *CommitteeDuty) Complete(outcome, reason string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done {
		return
	}
	d.done = true
	now := time.Now()
	r := d.r
	published := outcome == "published"
	attrs := []otellog.KeyValue{
		r.ref("pq.duty", d.id),
		otellog.Int("pq.revision", 0),
		otellog.String("pq.kind", "committee"),
		count("pq.slot", d.schedule.Slot),
		r.point("pq.terminal", now),
		otellog.String("pq.outcome", outcome),
		otellog.String("pq.reason", reason),
		// Equality with the scheduled broadcast time is on time.
		otellog.Bool("pq.late", published && d.publishedAt.After(d.schedule.Broadcast)),
		r.pointOr("pq.collection_closed", d.closed, "not_reached"),
	}
	switch {
	case d.submittedKnown:
		// The local count describes the submitted aggregate only if both are for the same vote.
		if d.signersKnown && d.sameVote && d.submitted <= d.available {
			attrs = append(attrs, otellog.Int("pq.available_signers", d.available))
		}
		attrs = append(attrs, otellog.Int("pq.selected_signers", d.submitted))
	case d.signersKnown:
		attrs = append(attrs, otellog.Int("pq.available_signers", d.available), otellog.Int("pq.selected_signers", d.selected))
	}
	if d.publication != "" {
		attrs = append(attrs, r.ref("pq.publication", d.publication))
	}
	if published {
		attrs = append(attrs, r.point("pq.published_at", d.publishedAt))
	}
	r.emit("pq.duty_completed", now, errorType(outcome == "failed", outcome, reason), attrs...)
}

type committeeDutyKey struct{}

func WithCommitteeDuty(ctx context.Context, d *CommitteeDuty) context.Context {
	if d == nil {
		return ctx
	}
	return context.WithValue(ctx, committeeDutyKey{}, d)
}

func CommitteeDutyFrom(ctx context.Context) *CommitteeDuty {
	d, _ := ctx.Value(committeeDutyKey{}).(*CommitteeDuty)
	return d
}

// PublishLink ties the publish call of an aggregate to its duty and to the operation that proved it, either can be missing.
type PublishLink struct {
	Duty      *CommitteeDuty
	Operation string
}

type publishLinkKey struct{}

func WithPublishLink(ctx context.Context, link PublishLink) context.Context {
	if link.Duty == nil && link.Operation == "" {
		return ctx
	}
	return context.WithValue(ctx, publishLinkKey{}, link)
}

type SlotClaims struct {
	Slot   uint64
	Claims uint64
}

// Message names a gossip message.
type Message struct {
	Topic    string
	GossipID string
}

// Selection is one block candidate built for a proposal, the proof identifies it when a block is published.
type Selection struct {
	ParentRoot [32]byte
	Proof      []byte
	// Set when no proof was packed, to empty or unavailable.
	Outcome    string
	Reason     string
	Operations []string
	Reused     []Message
	Records    int
	Claims     []SlotClaims
	at         time.Time
}

const candidateLimit = 4

// ProposalDuty follows one local proposal from the moment the node learns of it to the block broadcast. Its methods accept a nil receiver.
type ProposalDuty struct {
	r        *recorder
	id       string
	slot     uint64
	proposal time.Time

	mu         sync.Mutex
	candidates []Selection
	done       bool
}

// ScheduleProposal returns the duty of the slot, the first call for a slot is when the node learned of the proposal.
func ScheduleProposal(slot uint64, proposal time.Time) *ProposalDuty {
	r := active.Load()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if d, ok := r.proposals[slot]; ok {
		return d
	}
	// A hard bound whatever the order of the slots, the lowest slot goes first.
	for len(r.proposals) >= proposalLimit {
		oldest := slot
		for s := range r.proposals {
			oldest = min(oldest, s)
		}
		if oldest == slot {
			return nil
		}
		if !r.proposals[oldest].closed() {
			telemetry.CountEvictions(telemetry.FamilyPQ, "duty", 1)
		}
		delete(r.proposals, oldest)
	}
	now := time.Now()
	d := &ProposalDuty{r: r, id: "proposal-" + strconv.FormatUint(slot, 10), slot: slot, proposal: proposal}
	r.proposals[slot] = d
	r.emit("pq.duty_scheduled", now, "",
		r.ref("pq.duty", d.id),
		otellog.Int("pq.revision", 0),
		otellog.String("pq.kind", "proposal"),
		count("pq.slot", slot),
		r.point("pq.known", now),
		otellog.String("pq.proposal_unix_ns", unixNanos(proposal)),
	)
	return d
}

func ProposalDutyAt(slot uint64) *ProposalDuty {
	r := active.Load()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.proposals[slot]
}

func (d *ProposalDuty) closed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.done
}

// Select records a block candidate. A validator client may ask for several, so the duty closes when one of them is published.
func (d *ProposalDuty) Select(s Selection) {
	if d == nil {
		return
	}
	s.at = time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done {
		return
	}
	if len(d.candidates) >= candidateLimit {
		d.candidates = d.candidates[1:]
	}
	d.candidates = append(d.candidates, s)
}

// Published closes the duty with the candidate that the broadcast block carries. A block built elsewhere matches none and takes no local proof reference.
func (d *ProposalDuty) Published(p *Publish, parentRoot [32]byte, proof []byte) {
	if d == nil || p == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done || (p.Err == nil && p.Requested.IsZero()) {
		return
	}
	d.done = true
	// The candidates hold whole proofs, which a closed duty has no more use for.
	defer func() { d.candidates = nil }()
	var chosen *Selection
	for i := len(d.candidates) - 1; i >= 0; i-- {
		if c := &d.candidates[i]; c.ParentRoot == parentRoot && bytes.Equal(c.Proof, proof) {
			chosen = c
			break
		}
	}
	now := time.Now()
	r := d.r
	outcome, reason := "published", ReasonNone
	switch {
	case p.Err != nil:
		outcome, reason = "failed", ReasonOther
	case chosen != nil && chosen.Outcome != "":
		outcome, reason = chosen.Outcome, chosen.Reason
	}
	published := outcome == "published"
	attrs := []otellog.KeyValue{
		r.ref("pq.duty", d.id),
		otellog.Int("pq.revision", 0),
		otellog.String("pq.kind", "proposal"),
		count("pq.slot", d.slot),
		r.point("pq.terminal", now),
		otellog.String("pq.outcome", outcome),
		otellog.String("pq.reason", reason),
		// Equality with the scheduled proposal time is on time, so a block published inside its slot counts as late.
		otellog.Bool("pq.late", published && p.Requested.After(d.proposal)),
	}
	operations, reused, claims := []otellog.Value{}, []otellog.Value{}, []otellog.Value{}
	if chosen == nil {
		attrs = append(attrs, otellog.KeyValue{Key: "pq.selection_time", Value: missing("not_exposed")})
	} else {
		for _, id := range chosen.Operations {
			operations = append(operations, r.em.Ref(id))
		}
		for _, m := range chosen.Reused {
			reused = append(reused, otellog.MapValue(otellog.String("topic", m.Topic), otellog.String("gossip_id", m.GossipID)))
		}
		for _, c := range chosen.Claims {
			claims = append(claims, otellog.MapValue(count("slot", c.Slot), count("claims", c.Claims)))
		}
		attrs = append(attrs,
			r.point("pq.selection_time", chosen.at),
			otellog.String("pq.parent_root", hexBytes(chosen.ParentRoot[:])),
		)
		if chosen.Outcome == "" {
			attrs = append(attrs, otellog.Int("pq.attestation_records", chosen.Records), otellog.Slice("pq.claims_by_slot", claims...))
		}
	}
	attrs = append(attrs, otellog.Slice("pq.selected_operations", operations...), otellog.Slice("pq.reused_messages", reused...))
	if published {
		attrs = append(attrs, r.point("pq.published_at", p.Requested))
	}
	failed := outcome == "failed" || outcome == "unavailable"
	r.emit("pq.duty_completed", now, errorType(failed, outcome, reason), attrs...)
}
