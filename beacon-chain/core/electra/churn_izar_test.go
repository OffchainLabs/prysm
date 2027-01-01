package electra_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestComputeConsolidationEpochAndUpdateChurn_Izar(t *testing.T) {
	const (
		validators = 10_240
		coreSize   = 5_120
		balance    = 2048_000_000_000
	)
	core := make([]primitives.ValidatorIndex, coreSize)
	for i := range core {
		core[i] = primitives.ValidatorIndex(i)
	}
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(validators, balance), func(s *ethpb.BeaconStateIzar) error {
		s.AttestingSets[0].Core = core
		return nil
	})
	require.NoError(t, err)

	// The core holds half the active stake, so the consolidation churn is 160 ETH an epoch where the whole registry would give 320.
	const churn = primitives.Gwei(160_000_000_000)
	epoch, err := electra.ComputeConsolidationEpochAndUpdateChurn(t.Context(), st, churn+40_000_000_000)
	require.NoError(t, err)
	require.Equal(t, helpers.ActivationExitEpoch(0)+1, epoch)

	remaining, err := st.ConsolidationBalanceToConsume()
	require.NoError(t, err)
	require.Equal(t, churn-40_000_000_000, remaining)
}
