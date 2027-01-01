package epoch_processing

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

func RunBuilderPendingPaymentsTests(t *testing.T, config string) {
	runEpochProcessingTests(t, config, "builder_pending_payments", func(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
		return st, gloas.ProcessBuilderPendingPayments(t.Context(), st)
	})
}
