package core

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestAttesterDuties(t *testing.T) {
	helpers.ClearCache()

	depChainStart := params.BeaconConfig().MinGenesisActiveValidatorCount
	deposits, _, err := util.DeterministicDepositsAndKeys(depChainStart)
	require.NoError(t, err)
	eth1Data, err := util.DeterministicEth1Data(len(deposits))
	require.NoError(t, err)
	bs, err := transition.GenesisBeaconState(t.Context(), deposits, 0, eth1Data)
	require.NoError(t, err)

	s := &Service{}

	t.Run("single validator", func(t *testing.T) {
		duties, rpcErr := s.AttesterDuties(t.Context(), bs, 0, []primitives.ValidatorIndex{0})
		require.Equal(t, (*RpcError)(nil), rpcErr)
		require.Equal(t, 1, len(duties))
		duty := duties[0]
		assert.Equal(t, primitives.ValidatorIndex(0), duty.ValidatorIndex)
		assert.NotEqual(t, uint64(0), duty.CommitteeLength)
		assert.NotEqual(t, uint64(0), duty.CommitteesAtSlot)
	})

	t.Run("multiple validators", func(t *testing.T) {
		indices := []primitives.ValidatorIndex{0, 1, 2}
		duties, rpcErr := s.AttesterDuties(t.Context(), bs, 0, indices)
		require.Equal(t, (*RpcError)(nil), rpcErr)
		require.Equal(t, 3, len(duties))
	})

	t.Run("zero pubkey returns error", func(t *testing.T) {
		// Index far beyond the validator count should have a zero pubkey.
		badIndex := primitives.ValidatorIndex(depChainStart + 100)
		_, rpcErr := s.AttesterDuties(t.Context(), bs, 0, []primitives.ValidatorIndex{badIndex})
		require.NotNil(t, rpcErr)
		require.Equal(t, ErrorReason(BadRequest), rpcErr.Reason)
	})
}

func TestProposerDuties(t *testing.T) {
	helpers.ClearCache()

	depChainStart := params.BeaconConfig().MinGenesisActiveValidatorCount
	deposits, _, err := util.DeterministicDepositsAndKeys(depChainStart)
	require.NoError(t, err)
	eth1Data, err := util.DeterministicEth1Data(len(deposits))
	require.NoError(t, err)
	bs, err := transition.GenesisBeaconState(t.Context(), deposits, 0, eth1Data)
	require.NoError(t, err)

	s := &Service{}

	t.Run("basic OK", func(t *testing.T) {
		duties, rpcErr := s.ProposerDuties(t.Context(), bs, 0)
		require.Equal(t, (*RpcError)(nil), rpcErr)
		// Epoch 0 has SlotsPerEpoch slots, but slot 0 is skipped for proposer, so expect SlotsPerEpoch-1 duties.
		require.Equal(t, int(params.BeaconConfig().SlotsPerEpoch-1), len(duties))
	})

	t.Run("sorted by slot", func(t *testing.T) {
		duties, rpcErr := s.ProposerDuties(t.Context(), bs, 0)
		require.Equal(t, (*RpcError)(nil), rpcErr)
		for i := 1; i < len(duties); i++ {
			assert.Equal(t, true, duties[i-1].Slot <= duties[i].Slot, "duties should be sorted by slot")
		}
	})
}

func TestSyncCommitteeDuties(t *testing.T) {
	helpers.ClearCache()
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.AltairForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	numVals := uint64(11)
	st, _ := util.DeterministicGenesisStateAltair(t, numVals)
	vals := st.Validators()

	currCommittee := &ethpb.SyncCommittee{AggregatePubkey: make([]byte, 48)}
	for i := range 5 {
		currCommittee.Pubkeys = append(currCommittee.Pubkeys, vals[i].PublicKey)
	}
	// Add one pubkey twice to test duplicate positions.
	currCommittee.Pubkeys = append(currCommittee.Pubkeys, vals[0].PublicKey)
	require.NoError(t, st.SetCurrentSyncCommittee(currCommittee))

	nextCommittee := &ethpb.SyncCommittee{AggregatePubkey: make([]byte, 48)}
	for i := 5; i < 10; i++ {
		nextCommittee.Pubkeys = append(nextCommittee.Pubkeys, vals[i].PublicKey)
	}
	require.NoError(t, st.SetNextSyncCommittee(nextCommittee))

	s := &Service{}

	t.Run("current committee", func(t *testing.T) {
		duties, rpcErr := s.SyncCommitteeDuties(t.Context(), st, 0, 0, []primitives.ValidatorIndex{1})
		require.Equal(t, (*RpcError)(nil), rpcErr)
		require.Equal(t, 1, len(duties))
		assert.Equal(t, primitives.ValidatorIndex(1), duties[0].ValidatorIndex)
		require.Equal(t, 1, len(duties[0].ValidatorSyncCommitteeIndices))
		assert.Equal(t, uint64(1), duties[0].ValidatorSyncCommitteeIndices[0])
	})

	t.Run("validator with duplicate positions", func(t *testing.T) {
		duties, rpcErr := s.SyncCommitteeDuties(t.Context(), st, 0, 0, []primitives.ValidatorIndex{0})
		require.Equal(t, (*RpcError)(nil), rpcErr)
		require.Equal(t, 1, len(duties))
		// Validator 0 appears at index 0 and 5.
		require.Equal(t, 2, len(duties[0].ValidatorSyncCommitteeIndices))
	})

	t.Run("next committee", func(t *testing.T) {
		nextEpoch := params.BeaconConfig().EpochsPerSyncCommitteePeriod
		duties, rpcErr := s.SyncCommitteeDuties(t.Context(), st, nextEpoch, 0, []primitives.ValidatorIndex{5})
		require.Equal(t, (*RpcError)(nil), rpcErr)
		require.Equal(t, 1, len(duties))
		assert.Equal(t, primitives.ValidatorIndex(5), duties[0].ValidatorIndex)
	})

	t.Run("validator not in committee", func(t *testing.T) {
		// Validator 10 is not in either committee.
		duties, rpcErr := s.SyncCommitteeDuties(t.Context(), st, 0, 0, []primitives.ValidatorIndex{10})
		require.Equal(t, (*RpcError)(nil), rpcErr)
		require.Equal(t, 0, len(duties))
	})

	t.Run("zero pubkey returns error", func(t *testing.T) {
		badIndex := primitives.ValidatorIndex(numVals + 100)
		_, rpcErr := s.SyncCommitteeDuties(t.Context(), st, 0, 0, []primitives.ValidatorIndex{badIndex})
		require.NotNil(t, rpcErr)
		require.Equal(t, ErrorReason(BadRequest), rpcErr.Reason)
	})
}

func TestSyncCommitteeDutiesLastValidEpoch(t *testing.T) {
	t.Run("epoch 0", func(t *testing.T) {
		result := SyncCommitteeDutiesLastValidEpoch(0)
		expected := 2*params.BeaconConfig().EpochsPerSyncCommitteePeriod - 1
		assert.Equal(t, expected, result)
	})
}

func TestProposalDependentRootV2(t *testing.T) {
	helpers.ClearCache()

	// With SlotsPerEpoch=8 and epoch=2:
	//   attestation dependent root slot = prev_epoch_start - 1 = 8 - 1 = 7
	//   v1 proposer dependent root slot = epoch_start - 1     = 16 - 1 = 15
	// We set distinct roots at these slots so the test proves the fork
	// branch selects the right one.
	makeBlockRoots := func(t *testing.T) [][]byte {
		shr := params.BeaconConfig().SlotsPerHistoricalRoot
		roots := make([][]byte, shr)
		for i := range roots {
			roots[i] = make([]byte, 32)
			roots[i][0] = byte(i)
		}
		return roots
	}

	t.Run("post-Fulu uses prev_epoch_start minus 1", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.FuluForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		spe := params.BeaconConfig().SlotsPerEpoch
		st, _ := util.DeterministicGenesisStateFulu(t, 64)
		require.NoError(t, st.SetSlot(2*spe))
		require.NoError(t, st.SetBlockRoots(makeBlockRoots(t)))

		got, err := ProposalDependentRootV2(st, 2)
		require.NoError(t, err)
		// Post-Fulu: prev_epoch_start - 1 = SlotsPerEpoch - 1
		assert.Equal(t, byte(spe-1), got[0])
	})

	t.Run("pre-Fulu uses epoch_start minus 1", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.ElectraForkEpoch = 0
		cfg.FuluForkEpoch = 1000
		params.OverrideBeaconConfig(cfg)

		spe := params.BeaconConfig().SlotsPerEpoch
		st, _ := util.DeterministicGenesisStateElectra(t, 64)
		require.NoError(t, st.SetSlot(2*spe))
		require.NoError(t, st.SetBlockRoots(makeBlockRoots(t)))

		got, err := ProposalDependentRootV2(st, 2)
		require.NoError(t, err)
		// Pre-Fulu: epoch_start - 1 = 2*SlotsPerEpoch - 1
		assert.Equal(t, byte(2*spe-1), got[0])
	})
}

func TestPTCDependentRoot(t *testing.T) {
	spe := params.BeaconConfig().SlotsPerEpoch
	tests := []struct {
		name      string
		forkEpoch primitives.Epoch
		epoch     primitives.Epoch
		wantNil   bool
		wantSlot  primitives.Slot
	}{
		{name: "fork epoch uses epoch_start minus 1", forkEpoch: 2, epoch: 2, wantSlot: 2*spe - 1},
		{name: "fork epoch plus 1 uses prev_epoch_start minus 1", forkEpoch: 2, epoch: 3, wantSlot: 2*spe - 1},
		{name: "later epoch uses prev_epoch_start minus 1", forkEpoch: 2, epoch: 4, wantSlot: 3*spe - 1},
		{name: "fork at epoch 1 does not underflow", forkEpoch: 1, epoch: 1, wantSlot: spe - 1},
		{name: "epoch 2 after fork at epoch 1 uses prev_epoch_start minus 1", forkEpoch: 1, epoch: 2, wantSlot: spe - 1},
		{name: "fork at genesis underflows", forkEpoch: 0, epoch: 0, wantNil: true},
		{name: "epoch 1 after genesis fork underflows", forkEpoch: 0, epoch: 1, wantNil: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params.SetupTestConfigCleanup(t)
			cfg := params.BeaconConfig().Copy()
			cfg.GloasForkEpoch = tt.forkEpoch
			params.OverrideBeaconConfig(cfg)

			st, _ := util.DeterministicGenesisStateGloas(t, 64)
			require.NoError(t, st.SetSlot(4*spe))
			want := [32]byte{0xaa}
			require.NoError(t, st.UpdateBlockRootAtIndex(uint64(tt.wantSlot), want))

			got, err := PTCDependentRoot(st, tt.epoch)
			require.NoError(t, err)
			if tt.wantNil {
				require.IsNil(t, got)
				return
			}
			assert.Equal(t, want, [32]byte(got))
		})
	}
}

func TestPTCDuties_ForkBoundaryFuluToGloas(t *testing.T) {
	helpers.ClearCache()
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 1 // Epoch 0 is Fulu, epoch 1 is GloAS.
	params.OverrideBeaconConfig(cfg)

	// Create a Fulu state at epoch 0 (last Fulu epoch before GloAS fork).
	numVals := params.BeaconConfig().MinGenesisActiveValidatorCount
	st, _ := util.DeterministicGenesisStateFulu(t, numVals)

	indices := []primitives.ValidatorIndex{0, 1, 2}
	s := &Service{}

	t.Run("current Fulu epoch returns empty", func(t *testing.T) {
		duties, rpcErr := s.PTCDuties(t.Context(), st, 0, indices)
		require.Equal(t, (*RpcError)(nil), rpcErr)
		assert.Equal(t, 0, len(duties), "pre-GloAS epoch should yield no PTC assignments")
	})

	t.Run("next epoch at GloAS boundary returns empty on Fulu state", func(t *testing.T) {
		// Epoch 1 == GloasForkEpoch, so the epoch check passes, but the
		// state is still Fulu — PTC should NOT be computed.
		duties, rpcErr := s.PTCDuties(t.Context(), st, 1, indices)
		require.Equal(t, (*RpcError)(nil), rpcErr)
		assert.Equal(t, 0, len(duties),
			"GloAS-epoch PTC must not be computed from a Fulu state")
	})
}

func TestFindValidatorIndexInCommittee(t *testing.T) {
	committee := []primitives.ValidatorIndex{10, 20, 30}
	assert.Equal(t, uint64(0), findValidatorIndexInCommittee(committee, 10))
	assert.Equal(t, uint64(1), findValidatorIndexInCommittee(committee, 20))
	assert.Equal(t, uint64(2), findValidatorIndexInCommittee(committee, 30))
	// Not found returns 0.
	assert.Equal(t, uint64(0), findValidatorIndexInCommittee(committee, 99))
}

func TestInclusionListDuties(t *testing.T) {
	setup := func(t *testing.T, hezeEpoch primitives.Epoch) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		cfg.HezeForkEpoch = hezeEpoch
		params.OverrideBeaconConfig(cfg)
		helpers.ClearCache()
	}
	numVals := uint64(params.BeaconConfig().SlotsPerEpoch) * 8
	s := &Service{}

	t.Run("matches the spec assignment for every validator", func(t *testing.T) {
		setup(t, 0)
		st, _ := util.DeterministicGenesisStateGloas(t, numVals)
		indices := make([]primitives.ValidatorIndex, numVals)
		for i := range indices {
			indices[i] = primitives.ValidatorIndex(i)
		}
		for _, epoch := range []primitives.Epoch{0, 1} {
			duties, rpcErr := s.InclusionListDuties(t.Context(), st, epoch, indices)
			require.Equal(t, (*RpcError)(nil), rpcErr)
			got := make(map[primitives.ValidatorIndex]primitives.Slot, len(duties))
			for _, d := range duties {
				_, dup := got[d.ValidatorIndex]
				require.Equal(t, false, dup, "validator %d has two duties", d.ValidatorIndex)
				got[d.ValidatorIndex] = d.Slot
				assert.Equal(t, st.PubkeyAtIndex(d.ValidatorIndex), d.Pubkey)
			}
			want := make(map[primitives.ValidatorIndex]primitives.Slot)
			for _, idx := range indices {
				slot, ok, err := helpers.InclusionListCommitteeAssignment(t.Context(), st, epoch, idx)
				require.NoError(t, err)
				if ok {
					want[idx] = slot
				}
			}
			require.NotEqual(t, 0, len(want))
			require.DeepEqual(t, want, got)
		}
	})
	t.Run("duplicate indices give one duty", func(t *testing.T) {
		setup(t, 0)
		st, _ := util.DeterministicGenesisStateGloas(t, numVals)
		committee, err := helpers.InclusionListCommittee(t.Context(), st, 0)
		require.NoError(t, err)
		idx := committee[0]
		duties, rpcErr := s.InclusionListDuties(t.Context(), st, 0, []primitives.ValidatorIndex{idx, idx})
		require.Equal(t, (*RpcError)(nil), rpcErr)
		require.Equal(t, 1, len(duties))
		assert.Equal(t, primitives.Slot(0), duties[0].Slot)
	})
	t.Run("invalid index", func(t *testing.T) {
		setup(t, 0)
		st, _ := util.DeterministicGenesisStateGloas(t, numVals)
		_, rpcErr := s.InclusionListDuties(t.Context(), st, 0, []primitives.ValidatorIndex{primitives.ValidatorIndex(numVals)})
		require.NotNil(t, rpcErr)
		assert.Equal(t, ErrorReason(BadRequest), rpcErr.Reason)
	})
	t.Run("epoch too far after the state", func(t *testing.T) {
		setup(t, 0)
		st, _ := util.DeterministicGenesisStateGloas(t, numVals)
		_, rpcErr := s.InclusionListDuties(t.Context(), st, 2, []primitives.ValidatorIndex{0})
		require.NotNil(t, rpcErr)
		assert.Equal(t, ErrorReason(BadRequest), rpcErr.Reason)
	})
	t.Run("pre-Heze epoch is empty", func(t *testing.T) {
		setup(t, 1)
		st, _ := util.DeterministicGenesisStateGloas(t, numVals)
		duties, rpcErr := s.InclusionListDuties(t.Context(), st, 0, []primitives.ValidatorIndex{0, 1})
		require.Equal(t, (*RpcError)(nil), rpcErr)
		assert.Equal(t, 0, len(duties))
	})
}
