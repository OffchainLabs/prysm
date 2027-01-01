package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunRegistryUpdatesTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "registry_updates", func(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return st, electra.ProcessRegistryUpdates(t.Context(), st)
	})
}
