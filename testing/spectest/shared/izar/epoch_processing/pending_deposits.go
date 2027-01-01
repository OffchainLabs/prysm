package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunPendingDepositsTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "pending_deposits", func(_ *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return st, izar.ProcessPendingDeposits(st)
	})
}

func RunPendingDepositsChurnTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "pending_deposits_churn", func(_ *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return st, izar.ProcessPendingDeposits(st)
	})
}
