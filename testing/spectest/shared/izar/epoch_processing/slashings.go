package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunSlashingsTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "slashings", func(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return st, electra.ProcessSlashings(t.Context(), st)
	})
}
