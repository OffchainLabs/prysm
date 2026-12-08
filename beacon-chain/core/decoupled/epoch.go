package decoupled

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/pkg/errors"
)

// ProcessEpoch is PQ epoch processing without justification, inactivity and rewards.
func ProcessEpoch(ctx context.Context, st state.BeaconState) error {
	activeBalance, err := helpers.TotalActiveBalance(ctx, st)
	if err != nil {
		return err
	}
	if err := electra.ProcessRegistryUpdates(ctx, st); err != nil {
		return errors.Wrap(err, "could not process registry updates")
	}
	if err := electra.ProcessSlashings(ctx, st); err != nil {
		return err
	}
	if _, err := electra.ProcessEth1DataReset(st); err != nil {
		return err
	}
	if err := electra.ProcessPendingDeposits(ctx, st, primitives.Gwei(activeBalance)); err != nil {
		return err
	}
	if err := electra.ProcessPendingConsolidations(ctx, st); err != nil {
		return err
	}
	if err := gloas.ProcessBuilderPendingPayments(ctx, st); err != nil {
		return err
	}
	if err := electra.ProcessEffectiveBalanceUpdates(st); err != nil {
		return err
	}
	if _, err := electra.ProcessSlashingsReset(st); err != nil {
		return err
	}
	if _, err := electra.ProcessRandaoMixesReset(st); err != nil {
		return err
	}
	if _, err := electra.ProcessHistoricalDataUpdate(st); err != nil {
		return err
	}
	if _, err := electra.ProcessParticipationFlagUpdates(st); err != nil {
		return err
	}
	if err := gloas.ProcessProposerLookahead(ctx, st); err != nil {
		return err
	}
	if err := gloas.ProcessPTCWindow(ctx, st); err != nil {
		return err
	}
	return pq.ProcessAggregationCommitteeWindow(ctx, st)
}
