package state_native_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestExitEpochAndUpdateChurn_Izar(t *testing.T) {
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

	// The core holds half the active stake, so the exit churn is 320 ETH an epoch where the whole registry would give 640.
	const churn = primitives.Gwei(320_000_000_000)
	coreBalance, err := helpers.TotalCoreBalance(st)
	require.NoError(t, err)
	require.Equal(t, churn, helpers.ExitChurnLimitForVersion(st.Version(), primitives.Gwei(coreBalance)))

	exitEpoch, err := st.ExitEpochAndUpdateChurn(t.Context(), churn+80_000_000_000)
	require.NoError(t, err)
	require.Equal(t, helpers.ActivationExitEpoch(0)+1, exitEpoch)

	remaining, err := st.ExitBalanceToConsume()
	require.NoError(t, err)
	require.Equal(t, churn-80_000_000_000, remaining)
}
