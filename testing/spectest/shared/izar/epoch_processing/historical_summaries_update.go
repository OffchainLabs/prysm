package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunHistoricalSummariesUpdateTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "historical_summaries_update", func(_ *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return electra.ProcessHistoricalDataUpdate(st)
	})
}
