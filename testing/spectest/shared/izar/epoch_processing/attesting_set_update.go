package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunAttestingSetUpdateTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "attesting_set_update", func(_ *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return st, izar.ProcessAttestingSetUpdate(st)
	})
}
