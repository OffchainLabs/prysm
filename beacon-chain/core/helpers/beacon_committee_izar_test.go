package helpers_test

import (
	"slices"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

const committeeTestEpoch = primitives.Epoch(2)

// A state in epoch 2 with 128 active validators, of which only core and orbit attest, and root as the last block root of epoch 0.
func stateWithAttestingSetIzar(t *testing.T, core, orbit []primitives.ValidatorIndex, root byte) state.BeaconState {
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(128, maxEffectiveBalanceIzar), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = slotsPerEpoch.Mul(uint64(committeeTestEpoch))
		s.AttestingSets[committeeTestEpoch] = &ethpb.AttestingSet{Epoch: committeeTestEpoch, Core: core, Orbit: orbit, OrbitCandidateCount: uint64(128 - len(core))}
		s.BlockRoots[slotsPerEpoch-1][0] = root
		return nil
	})
	require.NoError(t, err)
	return st
}

func epochCommitteeMembers(t *testing.T, st state.BeaconState) []primitives.ValidatorIndex {
	start := params.BeaconConfig().SlotsPerEpoch.Mul(uint64(committeeTestEpoch))
	var members []primitives.ValidatorIndex
	for slot := start; slot < start+params.BeaconConfig().SlotsPerEpoch; slot++ {
		committees, err := helpers.BeaconCommittees(t.Context(), st, slot)
		require.NoError(t, err)
		for _, committee := range committees {
			members = append(members, committee...)
		}
	}
	slices.Sort(members)
	return members
}

func TestActiveValidatorIndices_Izar(t *testing.T) {
	helpers.ClearCache()
	st := stateWithAttestingSetIzar(t, []primitives.ValidatorIndex{3, 40, 90}, []primitives.ValidatorIndex{7, 41}, 1)
	want := []primitives.ValidatorIndex{3, 7, 40, 41, 90}

	indices, err := helpers.ActiveValidatorIndices(t.Context(), st, committeeTestEpoch)
	require.NoError(t, err)
	require.DeepEqual(t, want, indices)

	count, err := helpers.ActiveValidatorCount(t.Context(), st, committeeTestEpoch)
	require.NoError(t, err)
	require.Equal(t, uint64(len(want)), count)

	// The cache answers the second read.
	helpers.CommitteeCache().Wg.Wait()
	indices, err = helpers.ActiveValidatorIndices(t.Context(), st, committeeTestEpoch)
	require.NoError(t, err)
	require.DeepEqual(t, want, indices)

	_, err = helpers.ActiveValidatorIndices(t.Context(), st, committeeTestEpoch+2)
	require.ErrorContains(t, "does not hold the attesting set", err)
}

func TestBeaconCommittees_Izar(t *testing.T) {
	helpers.ClearCache()
	core := make([]primitives.ValidatorIndex, 40)
	for i := range core {
		core[i] = primitives.ValidatorIndex(2 * i)
	}
	orbit := []primitives.ValidatorIndex{81, 95, 127}
	st := stateWithAttestingSetIzar(t, core, orbit, 1)
	want := slices.Sorted(slices.Values(append(slices.Clone(core), orbit...)))

	require.DeepEqual(t, want, epochCommitteeMembers(t, st))

	helpers.CommitteeCache().Wg.Wait()
	require.DeepEqual(t, want, epochCommitteeMembers(t, st))

	require.NoError(t, helpers.UpdateCommitteeCache(t.Context(), st, committeeTestEpoch))
	require.DeepEqual(t, want, epochCommitteeMembers(t, st))
}

func TestBeaconCommittees_Izar_SameSeedDifferentAttestingSet(t *testing.T) {
	helpers.ClearCache()
	first := stateWithAttestingSetIzar(t, []primitives.ValidatorIndex{1, 2, 3, 4}, []primitives.ValidatorIndex{5}, 1)
	second := stateWithAttestingSetIzar(t, []primitives.ValidatorIndex{10, 20, 30, 40}, []primitives.ValidatorIndex{50}, 2)

	attester := params.BeaconConfig().DomainBeaconAttester
	firstSeed, err := helpers.Seed(first, committeeTestEpoch, attester)
	require.NoError(t, err)
	secondSeed, err := helpers.Seed(second, committeeTestEpoch, attester)
	require.NoError(t, err)
	require.Equal(t, firstSeed, secondSeed)

	require.DeepEqual(t, []primitives.ValidatorIndex{1, 2, 3, 4, 5}, epochCommitteeMembers(t, first))
	helpers.CommitteeCache().Wg.Wait()
	require.DeepEqual(t, []primitives.ValidatorIndex{10, 20, 30, 40, 50}, epochCommitteeMembers(t, second))
}

func TestBeaconCommittees_Izar_IgnoresCommitteesCachedBeforeTheFork(t *testing.T) {
	helpers.ClearCache()
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	start := slotsPerEpoch.Mul(uint64(committeeTestEpoch))
	before, err := util.NewBeaconStateHeze(func(s *ethpb.BeaconStateHeze) error {
		s.Slot = start
		s.Validators = make([]*ethpb.Validator, 128)
		s.Balances = make([]uint64, 128)
		for i := range s.Validators {
			s.Validators[i] = &ethpb.Validator{
				PublicKey:             make([]byte, 48),
				WithdrawalCredentials: make([]byte, 32),
				EffectiveBalance:      params.BeaconConfig().MaxEffectiveBalance,
				ExitEpoch:             params.BeaconConfig().FarFutureEpoch,
				WithdrawableEpoch:     params.BeaconConfig().FarFutureEpoch,
			}
			s.Balances[i] = params.BeaconConfig().MaxEffectiveBalance
		}
		return nil
	})
	require.NoError(t, err)
	attesting := []primitives.ValidatorIndex{1, 2, 3, 4, 5}
	after := stateWithAttestingSetIzar(t, attesting[:4], attesting[4:], 1)

	attester := params.BeaconConfig().DomainBeaconAttester
	seedBefore, err := helpers.Seed(before, committeeTestEpoch, attester)
	require.NoError(t, err)
	seedAfter, err := helpers.Seed(after, committeeTestEpoch, attester)
	require.NoError(t, err)
	require.Equal(t, seedBefore, seedAfter)
	require.NoError(t, helpers.UpdateCommitteeCache(t.Context(), before, committeeTestEpoch))

	require.DeepEqual(t, attesting, epochCommitteeMembers(t, after))

	helpers.ClearCache()
	require.NoError(t, helpers.UpdateCommitteeCache(t.Context(), before, committeeTestEpoch))
	var members []primitives.ValidatorIndex
	for slot := start; slot < start+slotsPerEpoch; slot++ {
		committee, err := helpers.BeaconCommitteeFromState(t.Context(), after, slot, 0)
		require.NoError(t, err)
		members = append(members, committee...)
	}
	slices.Sort(members)
	require.DeepEqual(t, attesting, members)
}

func TestCommitteeCacheKey(t *testing.T) {
	seed := [32]byte{9}
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	t.Run("before izar", func(t *testing.T) {
		st, err := util.NewBeaconStateGloas()
		require.NoError(t, err)
		key, err := helpers.CommitteeCacheKey(st, committeeTestEpoch, seed)
		require.NoError(t, err)
		require.Equal(t, seed, key)
	})

	st, err := util.NewBeaconStateIzar(func(s *ethpb.BeaconStateIzar) error {
		s.Slot = slotsPerEpoch.Mul(4)
		s.BlockRoots[slotsPerEpoch-1][0] = 1
		s.BlockRoots[2*slotsPerEpoch-1][0] = 2
		return nil
	})
	require.NoError(t, err)
	rootKey := func(slot primitives.Slot) [32]byte {
		root, err := st.BlockRootAtIndex(uint64(slot))
		require.NoError(t, err)
		return hash.Hash(append(seed[:], root...))
	}

	t.Run("genesis sets", func(t *testing.T) {
		for _, epoch := range []primitives.Epoch{0, 1} {
			key, err := helpers.CommitteeCacheKey(st, epoch, seed)
			require.NoError(t, err)
			require.Equal(t, seed, key)
		}
	})
	t.Run("set picked one epoch ahead", func(t *testing.T) {
		key, err := helpers.CommitteeCacheKey(st, 2, seed)
		require.NoError(t, err)
		require.Equal(t, rootKey(slotsPerEpoch-1), key)

		key, err = helpers.CommitteeCacheKey(st, 3, seed)
		require.NoError(t, err)
		require.Equal(t, rootKey(2*slotsPerEpoch-1), key)
	})
	t.Run("set picked by the upgrade", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.IzarForkEpoch = 2
		params.OverrideBeaconConfig(cfg)

		for _, epoch := range []primitives.Epoch{2, 3} {
			key, err := helpers.CommitteeCacheKey(st, epoch, seed)
			require.NoError(t, err)
			require.Equal(t, rootKey(2*slotsPerEpoch-1), key)
		}
	})
}

func TestBeaconProposerIndexAtSlot_Izar_DrawsFromAttestingCandidates(t *testing.T) {
	helpers.ClearCache()
	st := stateWithAttestingSetIzar(t, []primitives.ValidatorIndex{0}, nil, 1)
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	// Epoch 4 is outside the lookahead of a state in epoch 2, so the proposer is computed from the registry.
	proposers := make(map[primitives.ValidatorIndex]bool)
	for slot := slotsPerEpoch.Mul(4); slot < slotsPerEpoch.Mul(5); slot++ {
		proposer, err := helpers.BeaconProposerIndexAtSlot(t.Context(), st, slot)
		require.NoError(t, err)
		proposers[proposer] = true
	}
	require.Equal(t, true, len(proposers) > 1)
}
