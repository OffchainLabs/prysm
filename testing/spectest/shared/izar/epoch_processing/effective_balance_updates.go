package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunEffectiveBalanceUpdatesTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "effective_balance_updates", func(_ *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return st, electra.ProcessEffectiveBalanceUpdates(st)
	})
}
