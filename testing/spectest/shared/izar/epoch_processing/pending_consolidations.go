package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunPendingConsolidationsTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "pending_consolidations", func(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return st, electra.ProcessPendingConsolidations(t.Context(), st)
	})
}
