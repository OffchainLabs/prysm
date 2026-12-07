package slashings

import (
	"context"
	"fmt"
	"sort"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// PendingProposerSlashingsPQ returns the PQ proposer slashings that can be included into a block.
// It returns at most MAX_PROPOSER_SLASHINGS of them, unless `noLimit` is true.
// It drops the slashings whose proposer can no longer be slashed.
func (p *Pool) PendingProposerSlashingsPQ(ctx context.Context, state state.ReadOnlyBeaconState, noLimit bool) []*ethpb.ProposerSlashingPQ {
	p.lock.Lock()
	defer p.lock.Unlock()

	_, span := trace.StartSpan(ctx, "operations.PendingProposerSlashingsPQ")
	defer span.End()

	maxSlashings := params.BeaconConfig().MaxProposerSlashings
	if noLimit {
		maxSlashings = uint64(len(p.pendingProposerSlashingPQ))
	}

	pending := make([]*ethpb.ProposerSlashingPQ, 0, maxSlashings)
	for i := 0; i < len(p.pendingProposerSlashingPQ); i++ {
		if uint64(len(pending)) >= maxSlashings {
			break
		}

		slashing := p.pendingProposerSlashingPQ[i]
		valid, err := p.validatorSlashingPreconditionCheck(state, slashing.Header_1.Header.ProposerIndex)

		if err != nil {
			log.WithError(err).Error("Could not validate PQ proposer slashing")
			continue
		}

		if !valid {
			p.pendingProposerSlashingPQ = append(p.pendingProposerSlashingPQ[:i], p.pendingProposerSlashingPQ[i+1:]...)
			i--
			continue
		}

		pending = append(pending, slashing)
	}

	return pending
}

// InsertProposerSlashingPQ verifies a PQ proposer slashing against `state` and adds it to the pool.
// It fails if the slashing is invalid, if its proposer cannot be slashed or was included recently,
// or if the pool already holds a slashing for the same proposer.
func (p *Pool) InsertProposerSlashingPQ(ctx context.Context, state state.ReadOnlyBeaconState, slashing *ethpb.ProposerSlashingPQ) error {
	p.lock.Lock()
	defer p.lock.Unlock()
	_, span := trace.StartSpan(ctx, "operations.InsertProposerSlashingPQ")
	defer span.End()

	if err := blocks.VerifyProposerSlashingPQ(state, slashing); err != nil {
		return fmt.Errorf("could not verify PQ proposer slashing: %w", err)
	}

	index := slashing.Header_1.Header.ProposerIndex
	ok, err := p.validatorSlashingPreconditionCheck(state, index)
	if err != nil {
		return fmt.Errorf("could not check whether validator %d can be slashed: %w", index, err)
	}
	if !ok {
		return fmt.Errorf("validator at index %d cannot be slashed", index)
	}

	found := p.searchProposerSlashingPQ(index)
	if found != len(p.pendingProposerSlashingPQ) && p.pendingProposerSlashingPQ[found].Header_1.Header.ProposerIndex == index {
		return fmt.Errorf("a PQ proposer slashing for validator %d is already pending", index)
	}

	p.pendingProposerSlashingPQ = append(p.pendingProposerSlashingPQ, nil)
	copy(p.pendingProposerSlashingPQ[found+1:], p.pendingProposerSlashingPQ[found:])
	p.pendingProposerSlashingPQ[found] = slashing

	return nil
}

// MarkIncludedProposerSlashingPQ removes the pending PQ proposer slashing of the proposer of `ps`.
// It is called for every PQ proposer slashing of a canonical block, so it is not included again.
func (p *Pool) MarkIncludedProposerSlashingPQ(ps *ethpb.ProposerSlashingPQ) {
	p.lock.Lock()
	defer p.lock.Unlock()

	index := ps.Header_1.Header.ProposerIndex
	i := p.searchProposerSlashingPQ(index)
	if i != len(p.pendingProposerSlashingPQ) && p.pendingProposerSlashingPQ[i].Header_1.Header.ProposerIndex == index {
		p.pendingProposerSlashingPQ = append(p.pendingProposerSlashingPQ[:i], p.pendingProposerSlashingPQ[i+1:]...)
	}

	p.included[index] = true
	numProposerSlashingsIncluded.Inc()
}

// searchProposerSlashingPQ returns the position of the first pending PQ proposer slashing
// whose proposer index is at least `index`. The caller must hold the lock.
func (p *Pool) searchProposerSlashingPQ(index primitives.ValidatorIndex) int {
	return sort.Search(len(p.pendingProposerSlashingPQ), func(i int) bool {
		return p.pendingProposerSlashingPQ[i].Header_1.Header.ProposerIndex >= index
	})
}
