package helpers_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

const maxEffectiveBalanceIzar = 2048_000_000_000

func stateWithCoreIzar(t *testing.T, validators int, core []primitives.ValidatorIndex) state.BeaconState {
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(validators, maxEffectiveBalanceIzar), func(s *ethpb.BeaconStateIzar) error {
		s.AttestingSets[0].Core = core
		return nil
	})
	require.NoError(t, err)
	return st
}

func TestTotalCoreBalance(t *testing.T) {
	st := stateWithCoreIzar(t, 4, []primitives.ValidatorIndex{1, 3})
	total, err := helpers.TotalCoreBalance(st)
	require.NoError(t, err)
	require.Equal(t, uint64(2*maxEffectiveBalanceIzar), total)

	t.Run("empty core", func(t *testing.T) {
		total, err := helpers.TotalCoreBalance(stateWithCoreIzar(t, 4, nil))
		require.NoError(t, err)
		require.Equal(t, params.BeaconConfig().EffectiveBalanceIncrement, total)
	})

	t.Run("state without the attesting set of its epoch", func(t *testing.T) {
		require.NoError(t, st.SetSlot(fieldparams.AttestingSetEpochs*params.BeaconConfig().SlotsPerEpoch))
		_, err := helpers.TotalCoreBalance(st)
		require.ErrorContains(t, "does not hold the attesting set", err)
	})
}

func TestChurnBalance(t *testing.T) {
	st := stateWithCoreIzar(t, 4, []primitives.ValidatorIndex{1, 3})
	balance, err := helpers.ChurnBalance(t.Context(), st)
	require.NoError(t, err)
	require.Equal(t, uint64(2*maxEffectiveBalanceIzar), balance)

	t.Run("total active balance before Izar", func(t *testing.T) {
		st, _ := util.DeterministicGenesisStateElectra(t, 8)
		want, err := helpers.TotalActiveBalance(t.Context(), st)
		require.NoError(t, err)
		balance, err := helpers.ChurnBalance(t.Context(), st)
		require.NoError(t, err)
		require.Equal(t, want, balance)
	})
}

func TestActivationChurnLimitForVersion_Izar(t *testing.T) {
	cfg := params.BeaconConfig()
	floor := primitives.Gwei(cfg.MinPerEpochChurnLimitElectra)
	perIncrement := primitives.Gwei(cfg.EffectiveBalanceIncrement * cfg.ActivationChurnLimitQuotientIzar)

	require.Equal(t, floor, helpers.ActivationChurnLimitForVersion(version.Izar, 1))
	require.Equal(t, floor, helpers.ActivationChurnLimitForVersion(version.Izar, floor*primitives.Gwei(cfg.ActivationChurnLimitQuotientIzar)+111))
	require.Equal(t, primitives.Gwei(200*cfg.EffectiveBalanceIncrement), helpers.ActivationChurnLimitForVersion(version.Izar, 200*perIncrement+111))

	uncapped := primitives.Gwei(2 * cfg.MaxPerEpochActivationChurnLimitGloas)
	require.Equal(t, uncapped, helpers.ActivationChurnLimitForVersion(version.Izar, uncapped*primitives.Gwei(cfg.ActivationChurnLimitQuotientIzar)))
	require.Equal(t, primitives.Gwei(cfg.MaxPerEpochActivationChurnLimitGloas), helpers.ActivationChurnLimitForVersion(version.Heze, uncapped*primitives.Gwei(cfg.ChurnLimitQuotientGloas)))
}

func TestCoreEntryChurnLimit(t *testing.T) {
	cfg := params.BeaconConfig()
	floor := primitives.Gwei(cfg.MinPerEpochChurnLimitElectra)
	perIncrement := primitives.Gwei(cfg.EffectiveBalanceIncrement * cfg.CoreEntryChurnLimitQuotient)

	require.Equal(t, floor, helpers.CoreEntryChurnLimit(1))
	require.Equal(t, floor, helpers.CoreEntryChurnLimit(floor*primitives.Gwei(cfg.CoreEntryChurnLimitQuotient)+111))
	require.Equal(t, primitives.Gwei(200*cfg.EffectiveBalanceIncrement), helpers.CoreEntryChurnLimit(200*perIncrement+111))
}
