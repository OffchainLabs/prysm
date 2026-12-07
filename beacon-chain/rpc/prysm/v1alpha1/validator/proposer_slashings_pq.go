package validator

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	v "github.com/OffchainLabs/prysm/v7/beacon-chain/core/validators"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// getSlashingsPQ returns the pending PQ proposer and attester slashings that a block built on `head` can include.
// Each slashing is applied in turn to a copy of `head`. A slashing that conflicts with an earlier one is left out.
// `head` itself is not modified.
func (vs *Server) getSlashingsPQ(ctx context.Context, head state.BeaconState) ([]*ethpb.ProposerSlashingPQ, []ethpb.AttSlashing) {
	proposerSlashings := vs.SlashingsPool.PendingProposerSlashingsPQ(ctx, head, false /*noLimit*/)
	attSlashings := vs.SlashingsPool.PendingAttesterSlashings(ctx, head, false /*noLimit*/)
	validProposerSlashings := make([]*ethpb.ProposerSlashingPQ, 0, len(proposerSlashings))
	validAttSlashings := make([]ethpb.AttSlashing, 0, len(attSlashings))
	if len(proposerSlashings) == 0 && len(attSlashings) == 0 {
		return validProposerSlashings, validAttSlashings
	}

	st := head.Copy()

	// ExitInformation is expensive to compute, only do it if we need it.
	exitInfo := v.ExitInformation(st)
	if err := helpers.UpdateTotalActiveBalanceCache(ctx, st, exitInfo.TotalActiveBalance); err != nil {
		log.WithError(err).Warn("Could not update total active balance cache")
	}

	for _, slashing := range proposerSlashings {
		next, err := blocks.ProcessProposerSlashingsPQ(ctx, st, []*ethpb.ProposerSlashingPQ{slashing}, exitInfo)
		if err != nil {
			log.WithError(err).Warn("Could not validate PQ proposer slashing for block inclusion")
			continue
		}

		st = next
		validProposerSlashings = append(validProposerSlashings, slashing)
	}

	for _, slashing := range attSlashings {
		if _, ok := slashing.(*ethpb.AttesterSlashingPQ); !ok {
			continue
		}

		next, err := blocks.ProcessAttesterSlashing(ctx, st, slashing, exitInfo)
		if err != nil {
			log.WithError(err).Warn("Could not validate PQ attester slashing for block inclusion")
			continue
		}

		st = next
		validAttSlashings = append(validAttSlashings, slashing)
	}

	return validProposerSlashings, validAttSlashings
}
