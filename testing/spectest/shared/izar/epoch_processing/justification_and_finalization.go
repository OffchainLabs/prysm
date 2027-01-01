package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/epoch/precompute"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunJustificationAndFinalizationTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "justification_and_finalization", func(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
		vp, bp, err := electra.InitializePrecomputeValidators(t.Context(), st)
		if err != nil {
			return nil, err
		}
		_, bp, err = electra.ProcessEpochParticipation(t.Context(), st, bp, vp)
		if err != nil {
			return nil, err
		}
		return precompute.ProcessJustificationAndFinalizationPreCompute(st, bp)
	})
}
