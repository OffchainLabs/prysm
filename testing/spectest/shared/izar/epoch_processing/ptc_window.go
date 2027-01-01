package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunPTCWindowTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "ptc_window", func(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return st, gloas.ProcessPTCWindow(t.Context(), st)
	})
}
