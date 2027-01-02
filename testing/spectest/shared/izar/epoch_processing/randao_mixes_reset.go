package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunRandaoMixesResetTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "randao_mixes_reset", func(_ *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return electra.ProcessRandaoMixesReset(st)
	})
}
