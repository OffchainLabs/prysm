package kv

import (
	"context"
	"fmt"
	"runtime"
	"sync"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/attestation"
	attaggregation "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/attestation/aggregation/attestations"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
)

// AggregateUnaggregatedAttestations aggregates the unaggregated attestations and saves the
// newly aggregated attestations in the pool.
// It tracks the unaggregated attestations that weren't able to aggregate to prevent
// the deletion of unaggregated attestations in the pool.
func (c *AttCaches) AggregateUnaggregatedAttestations(ctx context.Context) error {
	ctx, span := trace.StartSpan(ctx, "operations.attestations.kv.AggregateUnaggregatedAttestations")
	defer span.End()
	unaggregatedAtts := c.UnaggregatedAttestations()
	return c.aggregateUnaggregatedAtts(ctx, unaggregatedAtts)
}

func (c *AttCaches) aggregateUnaggregatedAtts(ctx context.Context, unaggregatedAtts []ethpb.Att) error {
	_, span := trace.StartSpan(ctx, "operations.attestations.kv.aggregateUnaggregatedAtts")
	defer span.End()

	attsByVerAndDataRoot := make(map[attestation.Id][]ethpb.Att, len(unaggregatedAtts))
	for _, att := range unaggregatedAtts {
		id, err := attestation.NewId(att, attestation.Data)
		if err != nil {
			return errors.Wrap(err, "could not create attestation ID")
		}
		attsByVerAndDataRoot[id] = append(attsByVerAndDataRoot[id], att)
	}

	// Aggregate unaggregated attestations from the pool and save them in the pool.
	// Track the unaggregated attestations that aren't able to aggregate.
	leftOverUnaggregatedAtt := make(map[attestation.Id]bool)

	leftOverUnaggregatedAtt = c.aggregateParallel(attsByVerAndDataRoot, leftOverUnaggregatedAtt)

	// Remove the unaggregated attestations from the pool that were successfully aggregated.
	aggregatedIds := make([]attestation.Id, 0, len(unaggregatedAtts))
	for _, att := range unaggregatedAtts {
		id, err := attestation.NewId(att, attestation.Full)
		if err != nil {
			return errors.Wrap(err, "could not create attestation ID")
		}
		if leftOverUnaggregatedAtt[id] {
			continue
		}
		aggregatedIds = append(aggregatedIds, id)
	}

	c.unAggregateAttLock.Lock()
	defer c.unAggregateAttLock.Unlock()
	for _, id := range aggregatedIds {
		delete(c.unAggregatedAtt, id)
	}
	return nil
}

// aggregateParallel aggregates attestations in parallel for `atts` and saves them in the pool,
// returns the unaggregated attestations that weren't able to aggregate.
// Given `n` CPU cores, it creates a channel of size `n` and spawns `n` goroutines to aggregate attestations
func (c *AttCaches) aggregateParallel(atts map[attestation.Id][]ethpb.Att, leftOver map[attestation.Id]bool) map[attestation.Id]bool {
	var leftoverLock sync.Mutex
	wg := sync.WaitGroup{}

	n := runtime.GOMAXPROCS(0) // defaults to the value of runtime.NumCPU
	ch := make(chan []ethpb.Att, n)
	for range n {
		wg.Go(func() {
			for as := range ch {
				aggregated, err := attaggregation.AggregateDisjointOneBitAtts(as)
				if err != nil {
					log.WithError(err).Error("Could not aggregate unaggregated attestations")
					continue
				}
				if aggregated == nil {
					log.Error("Nil aggregated attestation")
					continue
				}
				if aggregated.IsAggregated() {
					if err := c.SaveAggregatedAttestations([]ethpb.Att{aggregated}); err != nil {
						log.WithError(err).Error("Could not save aggregated attestation")
						continue
					}

					// Insert the merged bits once.
					if err := c.insertSeenBit(aggregated); err != nil {
						log.WithError(err).Debug("Could not insert seen bits of aggregated attestation")
					}
				} else {
					id, err := attestation.NewId(aggregated, attestation.Full)
					if err != nil {
						log.WithError(err).Error("Could not create attestation ID")
						continue
					}
					leftoverLock.Lock()
					leftOver[id] = true
					leftoverLock.Unlock()
				}
			}
		})
	}

	for _, as := range atts {
		ch <- as
	}

	close(ch)
	wg.Wait()

	return leftOver
}

// SaveAggregatedAttestation saves an aggregated attestation in cache.
func (c *AttCaches) SaveAggregatedAttestation(att ethpb.Att) error {
	if err := helpers.ValidateNilAttestation(att); err != nil {
		return err
	}
	if !att.IsAggregated() {
		return errors.New("attestation is not aggregated")
	}
	has, err := c.HasAggregatedAttestation(att)
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	seen, err := c.hasSeenBit(att)
	if err != nil {
		return err
	}
	if seen {
		return nil
	}

	id, err := attestation.NewId(att, attestation.Data)
	if err != nil {
		return errors.Wrap(err, "could not create attestation ID")
	}
	copiedAtt := att.Clone()

	c.aggregatedAttLock.Lock()
	defer c.aggregatedAttLock.Unlock()
	atts, ok := c.aggregatedAtt[id]
	if !ok {
		atts := []ethpb.Att{copiedAtt}
		c.aggregatedAtt[id] = atts
		return nil
	}

	atts, err = attaggregation.Aggregate(append(atts, copiedAtt))
	if err != nil {
		return err
	}
	c.aggregatedAtt[id] = atts

	return nil
}

// SaveAggregatedAttestations saves a list of aggregated attestations in cache.
func (c *AttCaches) SaveAggregatedAttestations(atts []ethpb.Att) error {
	for _, att := range atts {
		if err := c.SaveAggregatedAttestation(att); err != nil {
			log.WithError(err).Debug("Could not save aggregated attestation")
			if err := c.DeleteAggregatedAttestation(att); err != nil {
				log.WithError(err).Debug("Could not delete aggregated attestation")
			}
		}
	}
	return nil
}

// AggregatedAttestations returns the aggregated attestations in cache.
func (c *AttCaches) AggregatedAttestations() []ethpb.Att {
	c.aggregatedAttLock.RLock()
	defer c.aggregatedAttLock.RUnlock()

	atts := make([]ethpb.Att, 0)

	for _, a := range c.aggregatedAtt {
		atts = append(atts, a...)
	}

	return atts
}

// AggregatedAttestationsBySlotIndex returns the aggregated attestations in cache,
// filtered by committee index and slot.
func (c *AttCaches) AggregatedAttestationsBySlotIndex(
	ctx context.Context,
	slot primitives.Slot,
	committeeIndex primitives.CommitteeIndex,
) []*ethpb.Attestation {
	_, span := trace.StartSpan(ctx, "operations.attestations.kv.AggregatedAttestationsBySlotIndex")
	defer span.End()

	atts := make([]*ethpb.Attestation, 0)

	c.aggregatedAttLock.RLock()
	defer c.aggregatedAttLock.RUnlock()
	for _, as := range c.aggregatedAtt {
		if as[0].Version() == version.Phase0 && slot == as[0].GetData().Slot && committeeIndex == as[0].GetData().CommitteeIndex {
			for _, a := range as {
				att, ok := a.(*ethpb.Attestation)
				// This will never fail in practice because we asserted the version
				if ok {
					atts = append(atts, att)
				}
			}
		}
	}

	return atts
}

// AggregatedAttestationsBySlotIndexElectra returns the aggregated attestations in cache,
// filtered by committee index and slot.
func (c *AttCaches) AggregatedAttestationsBySlotIndexElectra(
	ctx context.Context,
	slot primitives.Slot,
	committeeIndex primitives.CommitteeIndex,
) []*ethpb.AttestationElectra {
	_, span := trace.StartSpan(ctx, "operations.attestations.kv.AggregatedAttestationsBySlotIndexElectra")
	defer span.End()

	atts := make([]*ethpb.AttestationElectra, 0)

	c.aggregatedAttLock.RLock()
	defer c.aggregatedAttLock.RUnlock()
	for _, as := range c.aggregatedAtt {
		if as[0].Version() >= version.Electra && slot == as[0].GetData().Slot && as[0].CommitteeBitsVal().BitAt(uint64(committeeIndex)) {
			for _, a := range as {
				att, ok := ethpb.AttestationElectraFromAtt(a)
				if ok {
					atts = append(atts, att)
				}
			}
		}
	}

	return atts
}

// DeleteAggregatedAttestation deletes the aggregated attestations in cache.
func (c *AttCaches) DeleteAggregatedAttestation(att ethpb.Att) error {
	if err := helpers.ValidateNilAttestation(att); err != nil {
		return err
	}
	if !att.IsAggregated() {
		return errors.New("attestation is not aggregated")
	}

	if err := c.insertSeenBit(att); err != nil {
		return err
	}

	id, err := attestation.NewId(att, attestation.Data)
	if err != nil {
		return errors.Wrap(err, "could not create attestation ID")
	}

	c.aggregatedAttLock.Lock()
	defer c.aggregatedAttLock.Unlock()
	attList, ok := c.aggregatedAtt[id]
	if !ok {
		return nil
	}

	filtered := make([]ethpb.Att, 0)
	for _, a := range attList {
		contains, err := att.GetAggregationBits().Contains(a.GetAggregationBits())
		if err != nil {
			return fmt.Errorf("aggregation bits contain: %w", err)
		}

		if contains {
			if err := c.insertSeenAggregatedAtt(a); err != nil {
				return fmt.Errorf("insert aggregated att: %w", err)
			}

			continue
		}

		// If the attestation in the cache doesn't contain the bits of the attestation to delete, we keep it in the cache.
		filtered = append(filtered, a)
	}

	if len(filtered) == 0 {
		delete(c.aggregatedAtt, id)
		return nil
	}

	c.aggregatedAtt[id] = filtered
	return nil
}

// HasAggregatedAttestation checks if the input attestations has already existed in cache.
func (c *AttCaches) HasAggregatedAttestation(att ethpb.Att) (bool, error) {
	if err := helpers.ValidateNilAttestation(att); err != nil {
		return false, err
	}

	has, err := c.hasAggregatedAtt(att)
	if err != nil {
		return false, fmt.Errorf("has aggregated att: %w", err)
	}

	if has {
		return true, nil
	}

	has, err = c.hasBlockAtt(att)
	if err != nil {
		return false, fmt.Errorf("has block att: %w", err)
	}

	if has {
		return true, nil
	}

	has, err = c.hasSeenAggregatedAtt(att)
	if err != nil {
		return false, fmt.Errorf("has seen aggregated att: %w", err)
	}

	if has {
		savedBySeenAggregatedCache.Inc()
		return true, nil
	}

	return false, nil
}

// hasAggregatedAtt checks if the attestation bits are contained in the aggregated attestation cache.
func (c *AttCaches) hasAggregatedAtt(att ethpb.Att) (bool, error) {
	id, err := attestation.NewId(att, attestation.Data)
	if err != nil {
		return false, fmt.Errorf("could not create attestation ID: %w", err)
	}

	c.aggregatedAttLock.RLock()
	defer c.aggregatedAttLock.RUnlock()

	cacheAtts, ok := c.aggregatedAtt[id]
	if !ok {
		return false, nil
	}

	for _, cacheAtt := range cacheAtts {
		if cacheAtt.GetAggregationBits().Len() != att.GetAggregationBits().Len() {
			continue
		}
		contains, err := cacheAtt.GetAggregationBits().Contains(att.GetAggregationBits())
		if err != nil {
			return false, fmt.Errorf("aggregation bits contains: %w", err)
		}

		if contains {
			return true, nil
		}
	}

	return false, nil
}

// hasBlockAtt checks if the attestation bits are contained in the block attestation cache.
func (c *AttCaches) hasBlockAtt(att ethpb.Att) (bool, error) {
	id, err := attestation.NewId(att, attestation.Data)
	if err != nil {
		return false, fmt.Errorf("could not create attestation ID: %w", err)
	}

	c.blockAttLock.RLock()
	defer c.blockAttLock.RUnlock()

	cacheAtts, ok := c.blockAtt[id]
	if !ok {
		return false, nil
	}

	for _, cacheAtt := range cacheAtts {
		if cacheAtt.GetAggregationBits().Len() != att.GetAggregationBits().Len() {
			continue
		}
		contains, err := cacheAtt.GetAggregationBits().Contains(att.GetAggregationBits())
		if err != nil {
			return false, fmt.Errorf("aggregation bits contains: %w", err)
		}

		if contains {
			return true, nil
		}
	}

	return false, nil
}

// hasSeenAggregatedAtt checks if the attestation bits are contained in the seen aggregated cache.
func (c *AttCaches) hasSeenAggregatedAtt(att ethpb.Att) (bool, error) {
	id, err := attestation.NewId(att, attestation.Data)
	if err != nil {
		return false, fmt.Errorf("could not create attestation ID: %w", err)
	}

	c.seenAggregatedAttLock.RLock()
	defer c.seenAggregatedAttLock.RUnlock()

	cacheAtts, ok := c.seenAggregatedAtt[id]
	if !ok {
		return false, nil
	}

	for _, cacheAtt := range cacheAtts {
		if cacheAtt.GetAggregationBits().Len() != att.GetAggregationBits().Len() {
			continue
		}
		contains, err := cacheAtt.GetAggregationBits().Contains(att.GetAggregationBits())
		if err != nil {
			return false, fmt.Errorf("aggregation bits contains: %w", err)
		}

		if contains {
			return true, nil
		}
	}

	return false, nil
}

// AggregatedAttestationCount returns the number of aggregated attestations key in the pool.
func (c *AttCaches) AggregatedAttestationCount() int {
	c.aggregatedAttLock.RLock()
	defer c.aggregatedAttLock.RUnlock()
	return len(c.aggregatedAtt)
}

// insertSeenAggregatedAtt inserts an attestation into the seen aggregated cache.
func (c *AttCaches) insertSeenAggregatedAtt(att ethpb.Att) error {
	id, err := attestation.NewId(att, attestation.Data)
	if err != nil {
		return fmt.Errorf("new ID: %w", err)
	}

	c.seenAggregatedAttLock.Lock()
	defer c.seenAggregatedAttLock.Unlock()

	cacheAtts, ok := c.seenAggregatedAtt[id]
	if !ok {
		c.seenAggregatedAtt[id] = []ethpb.Att{att.Clone()}
		return nil
	}

	// Check if attestation is already contained
	for _, cacheAtt := range cacheAtts {
		contains, err := cacheAtt.GetAggregationBits().Contains(att.GetAggregationBits())
		if err != nil {
			return fmt.Errorf("aggregation bits contains: %w", err)
		}

		if contains {
			return nil
		}
	}

	c.seenAggregatedAtt[id] = append(cacheAtts, att.Clone())
	return nil
}

// SeenAggregatedAttestationCount returns the number of keys in the seen aggregated cache.
func (c *AttCaches) SeenAggregatedAttestationCount() int {
	c.seenAggregatedAttLock.RLock()
	defer c.seenAggregatedAttLock.RUnlock()
	return len(c.seenAggregatedAtt)
}

// DeleteSeenAggregatedAttestationsBefore deletes all attestations from the seen cache
// with a slot less than the provided slot.
func (c *AttCaches) DeleteSeenAggregatedAttestationsBefore(expirySlot primitives.Slot) {
	c.seenAggregatedAttLock.Lock()
	defer c.seenAggregatedAttLock.Unlock()

	// The attestation ID contains the slot, so all attestations under the same ID
	// share the same slot. We only need to check the first attestation's slot
	// to determine whether to delete the entire entry.
	for id, atts := range c.seenAggregatedAtt {
		if len(atts) == 0 || atts[0].GetData().Slot < expirySlot {
			delete(c.seenAggregatedAtt, id)
		}
	}
}
