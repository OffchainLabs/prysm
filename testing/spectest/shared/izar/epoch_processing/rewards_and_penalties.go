package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunRewardsAndPenaltiesTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "rewards_and_penalties", func(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
		vp, bp, err := electra.InitializePrecomputeValidators(t.Context(), st)
		if err != nil {
			return nil, err
		}
		vp, bp, err = electra.ProcessEpochParticipation(t.Context(), st, bp, vp)
		if err != nil {
			return nil, err
		}
		return electra.ProcessRewardsAndPenaltiesPrecompute(st, bp, vp)
	})
}
