package izar_test

import (
	"slices"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

const (
	attestingSetEpoch = primitives.Epoch(2)
	smallBalance      = uint64(32_000_000_000)
	largeBalance      = uint64(64_000_000_000)
)

// Eight validators compete for four core seats, validators 5, 6 and 7 hold twice the stake of the rest.
func attestingSetState(t *testing.T, entryChurn uint64, opts ...func(*ethpb.BeaconStateIzar) error) state.BeaconState {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.CoreSize = 4
	cfg.OrbitSize = 2
	cfg.MinPerEpochChurnLimitElectra = entryChurn
	params.OverrideBeaconConfig(cfg)

	opts = append([]func(*ethpb.BeaconStateIzar) error{util.WithActiveValidatorsIzar(8, smallBalance), func(s *ethpb.BeaconStateIzar) error {
		for _, v := range s.Validators[5:] {
			v.EffectiveBalance = largeBalance
		}
		return nil
	}}, opts...)
	st, err := util.NewBeaconStateIzar(opts...)
	require.NoError(t, err)
	return st
}

func TestProcessAttestingSetUpdate(t *testing.T) {
	st := attestingSetState(t, 3*largeBalance+smallBalance)
	require.NoError(t, izar.ProcessAttestingSetUpdate(st))

	set, err := st.AttestingSet(attestingSetEpoch)
	require.NoError(t, err)
	require.Equal(t, 4, len(set.Core))
	require.Equal(t, true, slices.IsSorted(set.Core))
	require.DeepEqual(t, []primitives.ValidatorIndex{5, 6, 7}, set.Core[1:])

	require.Equal(t, 2, len(set.Orbit))
	require.Equal(t, true, slices.IsSorted(set.Orbit))
	require.Equal(t, uint64(4), set.OrbitCandidateCount)
	for _, idx := range set.Orbit {
		require.Equal(t, false, slices.Contains(set.Core, idx))
	}

	carry, err := st.CoreEntryBalance()
	require.NoError(t, err)
	require.Equal(t, primitives.Gwei(0), carry)
}

func TestProcessAttestingSetUpdate_EntrantWaitsForBudget(t *testing.T) {
	const entryChurn = uint64(100_000_000_000)
	st := attestingSetState(t, entryChurn)
	require.NoError(t, izar.ProcessAttestingSetUpdate(st))

	set, err := st.AttestingSet(attestingSetEpoch)
	require.NoError(t, err)
	require.Equal(t, 1, len(set.Core))
	require.Equal(t, true, set.Core[0] >= 5)
	require.Equal(t, uint64(7), set.OrbitCandidateCount)

	carry, err := st.CoreEntryBalance()
	require.NoError(t, err)
	require.Equal(t, primitives.Gwei(entryChurn-largeBalance), carry)
}

func TestProcessAttestingSetUpdate_ExitedCoreValidatorLeaves(t *testing.T) {
	st := attestingSetState(t, 0, func(s *ethpb.BeaconStateIzar) error {
		s.AttestingSets[attestingSetEpoch-1].Core = []primitives.ValidatorIndex{4, 5, 6, 7}
		s.Validators[4].ExitEpoch = attestingSetEpoch
		return nil
	})
	require.NoError(t, izar.ProcessAttestingSetUpdate(st))

	set, err := st.AttestingSet(attestingSetEpoch)
	require.NoError(t, err)
	require.DeepEqual(t, []primitives.ValidatorIndex{5, 6, 7}, set.Core)
	require.Equal(t, uint64(4), set.OrbitCandidateCount)
}
