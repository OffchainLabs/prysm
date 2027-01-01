package helpers_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestTotalActiveBalance_Izar(t *testing.T) {
	helpers.ClearCache()
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(5, maxEffectiveBalanceIzar), func(s *ethpb.BeaconStateIzar) error {
		s.AttestingSets[0].Core = []primitives.ValidatorIndex{1, 3}
		s.AttestingSets[0].Orbit = []primitives.ValidatorIndex{4}
		return nil
	})
	require.NoError(t, err)

	balance, err := helpers.TotalActiveBalance(t.Context(), st)
	require.NoError(t, err)
	require.Equal(t, uint64(3*maxEffectiveBalanceIzar), balance)

	stake, err := helpers.TotalActiveStake(t.Context(), st)
	require.NoError(t, err)
	require.Equal(t, uint64(5*maxEffectiveBalanceIzar), stake)

	t.Run("empty attesting set", func(t *testing.T) {
		balance, err := helpers.TotalActiveBalance(t.Context(), stateWithCoreIzar(t, 4, nil))
		require.NoError(t, err)
		require.Equal(t, params.BeaconConfig().EffectiveBalanceIncrement, balance)
	})

	t.Run("state without the attesting set of its epoch", func(t *testing.T) {
		require.NoError(t, st.SetSlot(fieldparams.AttestingSetEpochs*params.BeaconConfig().SlotsPerEpoch))
		_, err := helpers.TotalActiveBalance(t.Context(), st)
		require.ErrorContains(t, "does not hold the attesting set", err)
	})
}
