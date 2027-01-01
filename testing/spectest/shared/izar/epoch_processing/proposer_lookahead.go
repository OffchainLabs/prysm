package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunProposerLookaheadTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "proposer_lookahead", func(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return st, gloas.ProcessProposerLookahead(t.Context(), st)
	})
}
