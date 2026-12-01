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
	if ok {
		c.mu.Unlock()
		return
	}
	entry := &pqAggregateEntry{position: position, done: make(chan struct{}), owner: owner}
	c.entries[key] = slices.Insert(c.entries[key], at, entry)
	c.mu.Unlock()
	// Only a registered aggregator has a duty, an entry made for an unregistered request has none.
	var duty *pqtel.CommitteeDuty
	if owner != nil {
		if duty = vs.scheduleCommitteeDutyPQ(slot, index, position); duty != nil {
			c.mu.Lock()
			entry.duty = duty
			c.mu.Unlock()
		}
	}

	go func() {
		// Runs after the entry is done, which is when a request can fetch the proof.
		defer duty.Installed()
		defer close(entry.done)
		start, err := slots.StartTime(vs.TimeFetcher.GenesisTime(), slot)
		if err != nil {
			entry.err = err
			duty.Unserved("failed", pqtel.ReasonOther)
			return
		}
		cutoff := start.Add(params.BeaconConfig().AggregationCutoffPQ(position))
		// Registered after the cutoff, the ready time measures the registration and not the proving.
		stale := time.Now().After(cutoff)
		select {
		case <-time.After(time.Until(cutoff)):
		case <-vs.Ctx.Done():
			entry.err = vs.Ctx.Err()
			duty.Complete("cancelled", pqtel.ReasonShutdown)
			return
		}
		st, err := vs.HeadFetcher.HeadStateReadOnly(vs.Ctx)
		if err != nil {
			entry.err = err
			duty.Unserved("failed", pqtel.ReasonMissingState)
			return
		}
		// Subscriptions come in any order, so the earlier positions are read at the cutoff.
		c.mu.Lock()
		var previous *pqAggregateEntry
		if at := slices.Index(c.entries[key], entry); at > 0 {
			previous = c.entries[key][at-1]
		}
		c.mu.Unlock()
		duty.CollectionClosed()
		singles := vs.PQAttPool.All()
		entry.aggregate, entry.err = pqpool.BuildAggregate(pqtel.WithCommitteeDuty(vs.Ctx, duty), st, singles, slot, index, func(att *ethpb.AttestationPQ) (*pqpool.Aggregate, error) {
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
			duty.Unserved("failed", pqtel.ReasonBackendError)
		} else if entry.aggregate == nil {
			duty.Unserved("no_inputs", pqtel.ReasonNoInputs)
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
		CommitteesPerSlot: helpers.SlotCommitteeCount(active),
		Collection:        start.Add(cfg.AggregationCutoffPQ(position)),
		Broadcast:         start.Add(cfg.AggregateDuePQ(position)),
	})
}

// The duty is the one the signing aggregator registered, if it did. The proof may come from another position or another node, so its origin is found by the proof itself.
func (vs *Server) submittedAggregatePQ(signed *ethpb.SignedAggregateAttestationAndProofPQ) (pqtel.PublishLink, pqtel.Origin) {
	if !pqtel.Enabled() {
		return pqtel.PublishLink{}, pqtel.Origin{}
	}
	aggregate := signed.Message.Aggregate
	slot, index := aggregate.Data.Slot, aggregate.GetCommitteeIndex()
	var link pqtel.PublishLink
	var origin pqtel.Origin
	vs.pqAggregates.mu.Lock()
	entries := slices.Clone(vs.pqAggregates.entries[pqAggregateKey{slot: slot, index: index}])
	for _, e := range entries {
		if e.owner != nil && *e.owner == signed.Message.AggregatorIndex {
			link.Duty = e.duty
		}
	}
	vs.pqAggregates.mu.Unlock()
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
