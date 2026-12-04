package validator

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations/pqpool"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

type pqAggregateKey struct {
	slot  primitives.Slot
	index primitives.CommitteeIndex
}

type pqAggregateEntry struct {
	position  uint64
	done      chan struct{}
	aggregate *pqpool.Aggregate
	err       error
	// The validator that registered the position, nil for an entry made to serve an unregistered request.
	owner *primitives.ValidatorIndex
	duty  *pqtel.CommitteeDuty
	// Why the precomputation produced nothing, kept for a duty that is attached after it ran.
	unserved       string
	unservedReason string
}

type pqAggregateCache struct {
	// Held from the redundancy check to the save, so two submissions cannot both broadcast the same attesters.
	submit sync.Mutex
	mu     sync.Mutex
	// Sorted by position.
	entries map[pqAggregateKey][]*pqAggregateEntry
}

// The aggregator API carries no position, so it is read from the aggregation committee, and zero if that fails.
func (vs *Server) aggregatorPositionPQ(slot primitives.Slot, index primitives.CommitteeIndex, validator primitives.ValidatorIndex) uint64 {
	st, err := vs.HeadFetcher.HeadStateReadOnly(vs.Ctx)
	if err != nil {
		return 0
	}
	position, err := pq.AggregatorPosition(st, slot, index, validator)
	if err != nil {
		return 0
	}
	return uint64(max(position, 0))
}

// Proving starts at the cutoff of the aggregator so the aggregate is ready when the validator client asks for it.
func (vs *Server) RegisterAggregationDutyPQ(slot primitives.Slot, index primitives.CommitteeIndex, validator primitives.ValidatorIndex) {
	// The validator client subscribes its whole epoch again mid epoch, a slot the cache already forgot must not come back as a new duty.
	if slot+2 < vs.TimeFetcher.CurrentSlot() {
		return
	}
	vs.registerAggregationPositionPQ(slot, index, vs.aggregatorPositionPQ(slot, index, validator), &validator)
}

func (vs *Server) registerAggregationPositionPQ(slot primitives.Slot, index primitives.CommitteeIndex, position uint64, owner *primitives.ValidatorIndex) {
	key := pqAggregateKey{slot: slot, index: index}
	c := &vs.pqAggregates
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[pqAggregateKey][]*pqAggregateEntry)
	}
	// Duties are registered an epoch ahead, so old entries are measured against the clock.
	current := vs.TimeFetcher.CurrentSlot()
	for k := range c.entries {
		if k.slot+2 < current {
			for _, e := range c.entries[k] {
				e.duty.Expire()
			}
			delete(c.entries, k)
		}
	}
	at, ok := slices.BinarySearchFunc(c.entries[key], position, func(e *pqAggregateEntry, p uint64) int { return cmp.Compare(e.position, p) })
	var entry *pqAggregateEntry
	if ok {
		entry = c.entries[key][at]
		// An entry made for an unregistered request has no duty until the aggregator of its position registers.
		if entry.owner != nil || owner == nil {
			c.mu.Unlock()
			return
		}
		entry.owner = owner
	} else {
		entry = &pqAggregateEntry{position: position, done: make(chan struct{}), owner: owner}
		c.entries[key] = slices.Insert(c.entries[key], at, entry)
	}
	c.mu.Unlock()
	if owner != nil {
		if scheduled := vs.scheduleCommitteeDutyPQ(slot, index, position); scheduled != nil {
			c.mu.Lock()
			entry.duty = scheduled
			outcome, reason := entry.unserved, entry.unservedReason
			c.mu.Unlock()
			if outcome != "" {
				scheduled.Unserved(outcome, reason)
			}
		}
	}
	if ok {
		return
	}
	duty := func() *pqtel.CommitteeDuty {
		c.mu.Lock()
		defer c.mu.Unlock()
		return entry.duty
	}
	unserved := func(outcome, reason string) {
		c.mu.Lock()
		entry.unserved, entry.unservedReason = outcome, reason
		current := entry.duty
		c.mu.Unlock()
		current.Unserved(outcome, reason)
	}

	go func() {
		// Runs after the entry is done, which is when a request can fetch the proof.
		defer func() { duty().Installed() }()
		defer close(entry.done)
		start, err := slots.StartTime(vs.TimeFetcher.GenesisTime(), slot)
		if err != nil {
			entry.err = err
			unserved("failed", pqtel.ReasonOther)
			return
		}
		cutoff := start.Add(params.BeaconConfig().AggregationCutoffPQ(position))
		// Registered after the cutoff, the ready time measures the registration and not the proving.
		stale := time.Now().After(cutoff)
		select {
		case <-time.After(time.Until(cutoff)):
		case <-vs.Ctx.Done():
			entry.err = vs.Ctx.Err()
			duty().Complete("cancelled", pqtel.ReasonShutdown)
			return
		}
		st, err := vs.HeadFetcher.HeadStateReadOnly(vs.Ctx)
		if err != nil {
			entry.err = err
			unserved("failed", pqtel.ReasonMissingState)
			return
		}
		// Subscriptions come in any order, so the earlier positions are read at the cutoff.
		c.mu.Lock()
		var previous *pqAggregateEntry
		if at := slices.Index(c.entries[key], entry); at > 0 {
			previous = c.entries[key][at-1]
		}
		building := entry.duty
		c.mu.Unlock()
		building.CollectionClosed()
		singles := vs.PQAttPool.All()
		entry.aggregate, entry.err = pqpool.BuildAggregate(pqtel.WithCommitteeDuty(vs.Ctx, building), st, singles, slot, index, func(att *ethpb.AttestationPQ) (*pqpool.Aggregate, error) {
			// An earlier local aggregator with the same attesters has the proof already, or is building it.
			if previous != nil {
				select {
				case <-previous.done:
				case <-vs.Ctx.Done():
					return nil, vs.Ctx.Err()
				}
				if a := previous.aggregate; a != nil && pqpool.Contains(a.Att, att) {
					return a, nil
				}
			}
			return vs.PQAttPool.Covering(att)
		})
		if entry.err != nil {
			log.WithError(entry.err).WithField("slot", slot).Error("Could not build PQ aggregate ahead of time")
			unserved("failed", pqtel.ReasonBackendError)
		} else if entry.aggregate == nil {
			unserved("no_inputs", pqtel.ReasonNoInputs)
		}
		if entry.aggregate != nil && !stale {
			margin := time.Until(start.Add(params.BeaconConfig().AggregateDuePQ(position)))
			pqAggregateReadyOffset.Observe(time.Since(start).Seconds())
			pqAggregateDueMargin.Observe(margin.Seconds())
			if margin < 0 {
				pqAggregateLate.Inc()
			}
		}
	}()
}

func (vs *Server) scheduleCommitteeDutyPQ(slot primitives.Slot, index primitives.CommitteeIndex, position uint64) *pqtel.CommitteeDuty {
	if !pqtel.Enabled() {
		return nil
	}
	st, err := vs.HeadFetcher.HeadStateReadOnly(vs.Ctx)
	if err != nil {
		return nil
	}
	committee, err := helpers.BeaconCommitteeFromState(vs.Ctx, st, slot, index)
	if err != nil {
		return nil
	}
	active, err := helpers.ActiveValidatorCount(vs.Ctx, st, slots.ToEpoch(slot))
	if err != nil {
		return nil
	}
	start, err := slots.StartTime(vs.TimeFetcher.GenesisTime(), slot)
	if err != nil {
		return nil
	}
	cfg := params.BeaconConfig()
	return pqtel.ScheduleCommittee(pqtel.CommitteeSchedule{
		Slot:              uint64(slot),
		CommitteeIndex:    uint64(index),
		Position:          position,
		Members:           uint64(len(committee)),
		CommitteesPerSlot: helpers.SlotCommitteeCountAtEpoch(active, slots.ToEpoch(slot)),
		Collection:        start.Add(cfg.AggregationCutoffPQ(position)),
		Broadcast:         start.Add(cfg.AggregateDuePQ(position)),
	})
}

// The duty is the one the signing aggregator registered, if it did. The proof may come from another position or another node, so its origin is found by the proof itself.
func (vs *Server) submittedAggregatePQ(signed *ethpb.SignedAggregateAttestationAndProofPQ, dataRoot [32]byte) (pqtel.PublishLink, pqtel.Origin) {
	if !pqtel.Enabled() {
		return pqtel.PublishLink{}, pqtel.Origin{}
	}
	aggregate := signed.Message.Aggregate
	slot, index := aggregate.Data.Slot, aggregate.GetCommitteeIndex()
	var link pqtel.PublishLink
	var origin pqtel.Origin
	var own *pqAggregateEntry
	vs.pqAggregates.mu.Lock()
	entries := slices.Clone(vs.pqAggregates.entries[pqAggregateKey{slot: slot, index: index}])
	for _, e := range entries {
		if e.owner != nil && *e.owner == signed.Message.AggregatorIndex {
			own, link.Duty = e, e.duty
		}
	}
	vs.pqAggregates.mu.Unlock()
	if link.Duty != nil {
		// The count of local signers only describes this aggregate if the precomputation chose the same vote.
		sameVote := false
		select {
		case <-own.done:
			if own.aggregate != nil {
				root, err := own.aggregate.Att.Data.HashTreeRoot()
				sameVote = err == nil && root == dataRoot
			}
		default:
		}
		link.Duty.Submitted(int(aggregate.AggregationBits.Count()), sameVote) // lint:ignore uintcast -- a committee size
	}
	for _, e := range entries {
		select {
		case <-e.done:
			if e.aggregate != nil && bytes.Equal(e.aggregate.Proof, signed.Message.Proof) {
				origin = e.aggregate.Origin
			}
		default:
		}
	}
	link.Operation = origin.Operation
	return link, origin
}

// The request names no aggregator, so it gets the aggregate of the last position that is due and has the data asked for.
func (vs *Server) precomputedAggregatePQ(ctx context.Context, slot primitives.Slot, index primitives.CommitteeIndex, dataRoot [32]byte) (*pqpool.Aggregate, error) {
	cfg := params.BeaconConfig()
	start, err := slots.StartTime(vs.TimeFetcher.GenesisTime(), slot)
	if err != nil {
		return nil, err
	}
	// Half a delay of slack for a validator client whose clock runs ahead.
	now := time.Now().Add(cfg.SlotComponentDuration(cfg.AggregatorDelayBPS) / 2)
	vs.pqAggregates.mu.Lock()
	var due []*pqAggregateEntry
	for _, e := range vs.pqAggregates.entries[pqAggregateKey{slot: slot, index: index}] {
		if len(due) == 0 || !start.Add(cfg.AggregateDuePQ(e.position)).After(now) {
			due = append(due, e)
		}
	}
	vs.pqAggregates.mu.Unlock()
	matching := func(entry *pqAggregateEntry) (*pqpool.Aggregate, error) {
		if entry.err != nil || entry.aggregate == nil {
			return nil, entry.err
		}
		root, err := entry.aggregate.Att.Data.HashTreeRoot()
		if err != nil || root != dataRoot {
			return nil, err
		}
		return entry.aggregate, nil
	}
	for _, entry := range slices.Backward(due) {
		select {
		case <-entry.done:
		case <-ctx.Done():
			// A later position may hold more attesters, so an earlier proof is only used once the request runs out of time.
			for _, earlier := range slices.Backward(due) {
				select {
				case <-earlier.done:
					if aggregate, _ := matching(earlier); aggregate != nil {
						return aggregate, nil
					}
				default:
				}
			}
			return nil, ctx.Err()
		}
		aggregate, matchErr := matching(entry)
		if aggregate != nil {
			return aggregate, nil
		}
		if matchErr != nil {
			err = matchErr
		}
	}
	return nil, err
}
