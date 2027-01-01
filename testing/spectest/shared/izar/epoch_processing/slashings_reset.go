package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunSlashingsResetTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "slashings_reset", func(_ *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return electra.ProcessSlashingsReset(st)
	})
}
