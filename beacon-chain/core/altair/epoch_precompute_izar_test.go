package altair_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/altair"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func stateWithAttestingSetsIzar(t *testing.T, previous, current *ethpb.AttestingSet) state.BeaconState {
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(5, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = params.BeaconConfig().SlotsPerEpoch
		previous.Epoch, current.Epoch = 0, 1
		s.AttestingSets[0], s.AttestingSets[1] = previous, current
		return nil
	})
	require.NoError(t, err)
	return st
}

func TestInitializePrecomputeValidators_Izar(t *testing.T) {
	st := stateWithAttestingSetsIzar(t,
		&ethpb.AttestingSet{Core: []primitives.ValidatorIndex{0}, Orbit: []primitives.ValidatorIndex{1}},
		&ethpb.AttestingSet{Core: []primitives.ValidatorIndex{1, 2}, Orbit: []primitives.ValidatorIndex{3}},
	)
	vals, bal, err := altair.InitializePrecomputeValidators(t.Context(), st)
	require.NoError(t, err)

	wantPrev := []bool{true, true, false, false, false}
	wantCurrent := []bool{false, true, true, true, false}
	for i, v := range vals {
		require.Equal(t, wantPrev[i], v.IsActivePrevEpoch, "validator %d previous epoch", i)
		require.Equal(t, wantCurrent[i], v.IsActiveCurrentEpoch, "validator %d current epoch", i)
	}
	require.Equal(t, uint64(2*32_000_000_000), bal.ActivePrevEpoch)
	require.Equal(t, uint64(3*32_000_000_000), bal.ActiveCurrentEpoch)
	require.Equal(t, uint64(5*32_000_000_000), bal.TotalActiveStake)

	t.Run("attesting set index outside the registry", func(t *testing.T) {
		st := stateWithAttestingSetsIzar(t, &ethpb.AttestingSet{}, &ethpb.AttestingSet{Orbit: []primitives.ValidatorIndex{5}})
		_, _, err := altair.InitializePrecomputeValidators(t.Context(), st)
		require.ErrorContains(t, "attesting set index 5 out of range", err)
	})
}
