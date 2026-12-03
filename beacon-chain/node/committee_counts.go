package node

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
)

// validateGenesisCommitteeCounts checks X_COMMITTEE_COUNTS against the number of active validators of the genesis
// state `genesisState`. It does nothing if X_COMMITTEE_COUNTS is empty.
func validateGenesisCommitteeCounts(ctx context.Context, genesisState state.ReadOnlyBeaconState) error {
	cfg := params.BeaconConfig()
	if len(cfg.XCommitteeCounts) == 0 {
		return nil
	}

	activeValidators, err := helpers.ActiveValidatorCount(ctx, genesisState, cfg.GenesisEpoch)
	if err != nil {
		return fmt.Errorf("count the active validators of the genesis state: %w", err)
	}

	if err := cfg.ValidateCommitteeCountsAtGenesis(activeValidators); err != nil {
		return fmt.Errorf("validate the committee counts at genesis: %w", err)
	}

	return nil
}
