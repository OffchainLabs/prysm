package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunInactivityUpdatesTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "inactivity_updates", func(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
		vp, bp, err := electra.InitializePrecomputeValidators(t.Context(), st)
		if err != nil {
			return nil, err
		}
		vp, _, err = electra.ProcessEpochParticipation(t.Context(), st, bp, vp)
		if err != nil {
			return nil, err
		}
		st, _, err = electra.ProcessInactivityScores(t.Context(), st, vp)
		return st, err
	})
}
