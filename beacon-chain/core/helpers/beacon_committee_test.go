package helpers_test

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/slice"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func TestComputeCommittee_WithoutCache(t *testing.T) {
	helpers.ClearCache()

	// Create 10 committees
	committeeCount := uint64(10)
	validatorCount := committeeCount * params.BeaconConfig().TargetCommitteeSize
	validators := make([]*ethpb.Validator, validatorCount)

	for i := range validators {
		k := make([]byte, 48)
		copy(k, strconv.Itoa(i))
		validators[i] = &ethpb.Validator{
			PublicKey:             k,
			WithdrawalCredentials: make([]byte, 32),
			ExitEpoch:             params.BeaconConfig().FarFutureEpoch,
		}
	}

	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		Slot:        200,
		BlockRoots:  make([][]byte, params.BeaconConfig().SlotsPerHistoricalRoot),
		StateRoots:  make([][]byte, params.BeaconConfig().SlotsPerHistoricalRoot),
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)

	epoch := time.CurrentEpoch(state)
	indices, err := helpers.ActiveValidatorIndices(t.Context(), state, epoch)
	require.NoError(t, err)
	seed, err := helpers.Seed(state, epoch, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(t, err)
	committees, err := helpers.ComputeCommittee(indices, seed, 0, 1 /* Total committee*/)
	assert.NoError(t, err, "Could not compute committee")

	// Test shuffled indices are correct for index 5 committee
	index := uint64(5)
	committee5, err := helpers.ComputeCommittee(indices, seed, index, committeeCount)
	assert.NoError(t, err, "Could not compute committee")
	start := slice.SplitOffset(validatorCount, committeeCount, index)
	end := slice.SplitOffset(validatorCount, committeeCount, index+1)
	assert.DeepEqual(t, committee5, committees[start:end], "Committee has different shuffled indices")

	// Test shuffled indices are correct for index 9 committee
	index = uint64(9)
	committee9, err := helpers.ComputeCommittee(indices, seed, index, committeeCount)
	assert.NoError(t, err, "Could not compute committee")
	start = slice.SplitOffset(validatorCount, committeeCount, index)
	end = slice.SplitOffset(validatorCount, committeeCount, index+1)
	assert.DeepEqual(t, committee9, committees[start:end], "Committee has different shuffled indices")
}

func TestComputeCommittee_RegressionTest(t *testing.T) {
	helpers.ClearCache()

	indices := []primitives.ValidatorIndex{1, 3, 8, 16, 18, 19, 20, 23, 30, 35, 43, 46, 47, 54, 56, 58, 69, 70, 71, 83, 84, 85, 91, 96, 100, 103, 105, 106, 112, 121, 127, 128, 129, 140, 142, 144, 146, 147, 149, 152, 153, 154, 157, 160, 173, 175, 180, 182, 188, 189, 191, 194, 201, 204, 217, 221, 226, 228, 230, 231, 239, 241, 249, 250, 255}
	seed := [32]byte{68, 110, 161, 250, 98, 230, 161, 172, 227, 226, 99, 11, 138, 124, 201, 134, 38, 197, 0, 120, 6, 165, 122, 34, 19, 216, 43, 226, 210, 114, 165, 183}
	index := uint64(215)
	count := uint64(32)
	_, err := helpers.ComputeCommittee(indices, seed, index, count)
	require.ErrorContains(t, "index out of range", err)
}

func TestVerifyBitfieldLength_OK(t *testing.T) {
	helpers.ClearCache()

	bf := bitfield.Bitlist{0xFF, 0x01}
	committeeSize := uint64(8)
	assert.NoError(t, helpers.VerifyBitfieldLength(bf, committeeSize), "Bitfield is not validated when it was supposed to be")

	bf = bitfield.Bitlist{0xFF, 0x07}
	committeeSize = 10
	assert.NoError(t, helpers.VerifyBitfieldLength(bf, committeeSize), "Bitfield is not validated when it was supposed to be")
}

func TestVerifyBitfieldLength_Incorrect(t *testing.T) {
	helpers.ClearCache()

	bf := bitfield.NewBitlist(1)
	require.ErrorContains(t, "wanted participants bitfield length 2, got: 1", helpers.VerifyBitfieldLength(bf, 2))
}

func TestCommitteeAssignments_CannotRetrieveFutureEpoch(t *testing.T) {
	helpers.ClearCache()

	epoch := primitives.Epoch(1)
	state, err := state_native.New(&ethpb.BeaconState{
		Slot: 0, // Epoch 0.
	})
	require.NoError(t, err)
	_, err = helpers.CommitteeAssignments(t.Context(), state, epoch+1, nil)
	assert.ErrorContains(t, "can't be greater than next epoch", err)

	_, err = helpers.ProposerAssignments(t.Context(), state, epoch+1)
	assert.ErrorContains(t, "can't be greater than next epoch", err)
}

func TestCommitteeAssignments_NoProposerForSlot0(t *testing.T) {
	helpers.ClearCache()

	validators := make([]*ethpb.Validator, 4*params.BeaconConfig().SlotsPerEpoch)
	for i := range validators {
		var activationEpoch primitives.Epoch
		if i >= len(validators)/2 {
			activationEpoch = 3
		}
		validators[i] = &ethpb.Validator{
			ActivationEpoch: activationEpoch,
			ExitEpoch:       params.BeaconConfig().FarFutureEpoch,
		}
	}
	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		Slot:        2 * params.BeaconConfig().SlotsPerEpoch, // epoch 2
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)
	assignments, err := helpers.ProposerAssignments(t.Context(), state, 0)
	require.NoError(t, err, "Failed to determine Assignments")
	for _, slots := range assignments {
		for _, s := range slots {
			assert.NotEqual(t, uint64(0), s, "No proposer should be assigned to slot 0")
		}
	}
}

func TestCommitteeAssignments_CanRetrieve(t *testing.T) {
	// Initialize test with 256 validators, each slot and each index gets 4 validators.
	validators := make([]*ethpb.Validator, 4*params.BeaconConfig().SlotsPerEpoch)
	validatorIndices := make([]primitives.ValidatorIndex, len(validators))
	for i := range validators {
		// First 2 epochs only half validators are activated.
		var activationEpoch primitives.Epoch
		if i >= len(validators)/2 {
			activationEpoch = 3
		}
		validators[i] = &ethpb.Validator{
			ActivationEpoch: activationEpoch,
			ExitEpoch:       params.BeaconConfig().FarFutureEpoch,
		}
		validatorIndices[i] = primitives.ValidatorIndex(i)
	}

	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		Slot:        2 * params.BeaconConfig().SlotsPerEpoch, // epoch 2
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)

	tests := []struct {
		index          primitives.ValidatorIndex
		slot           primitives.Slot
		committee      []primitives.ValidatorIndex
		committeeIndex primitives.CommitteeIndex
		isProposer     bool
		proposerSlot   primitives.Slot
	}{
		{
			index:          0,
			slot:           78,
			committee:      []primitives.ValidatorIndex{0, 38},
			committeeIndex: 0,
			isProposer:     false,
		},
		{
			index:          1,
			slot:           71,
			committee:      []primitives.ValidatorIndex{1, 4},
			committeeIndex: 0,
			isProposer:     true,
			proposerSlot:   79,
		},
		{
			index:          11,
			slot:           90,
			committee:      []primitives.ValidatorIndex{31, 11},
			committeeIndex: 0,
			isProposer:     false,
		}, {
			index:          2,
			slot:           127, // 3rd epoch has more active validators
			committee:      []primitives.ValidatorIndex{89, 2, 81, 5},
			committeeIndex: 0,
			isProposer:     false,
		},
	}

	for i, tt := range tests {
		t.Run(fmt.Sprintf("%d", i), func(t *testing.T) {
			helpers.ClearCache()

			assignments, err := helpers.CommitteeAssignments(t.Context(), state, slots.ToEpoch(tt.slot), validatorIndices)
			require.NoError(t, err, "Failed to determine Assignments")
			cac := assignments[tt.index]
			assert.Equal(t, tt.committeeIndex, cac.CommitteeIndex, "Unexpected committeeIndex for validator index %d", tt.index)
			assert.Equal(t, tt.slot, cac.AttesterSlot, "Unexpected slot for validator index %d", tt.index)
			proposerAssignments, err := helpers.ProposerAssignments(t.Context(), state, slots.ToEpoch(tt.slot))
			require.NoError(t, err)
			if len(proposerAssignments[tt.index]) > 0 && proposerAssignments[tt.index][0] != tt.proposerSlot {
				t.Errorf("wanted proposer slot %d, got proposer slot %d for validator index %d",
					tt.proposerSlot, proposerAssignments[tt.index][0], tt.index)
			}
			assert.DeepEqual(t, tt.committee, cac.Committee, "Unexpected committee for validator index %d", tt.index)
		})
	}
}

func TestCommitteeAssignments_CannotRetrieveFuture(t *testing.T) {
	helpers.ClearCache()

	// Initialize test with 256 validators, each slot and each index gets 4 validators.
	validators := make([]*ethpb.Validator, 4*params.BeaconConfig().SlotsPerEpoch)
	for i := range validators {
		// First 2 epochs only half validators are activated.
		var activationEpoch primitives.Epoch
		if i >= len(validators)/2 {
			activationEpoch = 3
		}
		validators[i] = &ethpb.Validator{
			ActivationEpoch: activationEpoch,
			ExitEpoch:       params.BeaconConfig().FarFutureEpoch,
		}
	}

	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		Slot:        2 * params.BeaconConfig().SlotsPerEpoch, // epoch 2
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)
	assignments, err := helpers.ProposerAssignments(t.Context(), state, time.CurrentEpoch(state))
	require.NoError(t, err)
	require.NotEqual(t, 0, len(assignments), "wanted non-zero proposer index set")

	assignments, err = helpers.ProposerAssignments(t.Context(), state, time.CurrentEpoch(state)+1)
	require.NoError(t, err)
	require.NotEqual(t, 0, len(assignments), "wanted non-zero proposer index set")
}

func TestCommitteeAssignments_CannotRetrieveOlderThanSlotsPerHistoricalRoot(t *testing.T) {
	helpers.ClearCache()

	// Initialize test with 256 validators, each slot and each index gets 4 validators.
	validators := make([]*ethpb.Validator, 4*params.BeaconConfig().SlotsPerEpoch)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}

	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		Slot:        params.BeaconConfig().SlotsPerHistoricalRoot + 1,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)
	_, err = helpers.CommitteeAssignments(t.Context(), state, 0, nil)
	require.ErrorContains(t, "start slot 0 is smaller than the minimum valid start slot 1", err)
}

func TestCommitteeAssignments_EverySlotHasMin1Proposer(t *testing.T) {
	helpers.ClearCache()

	// Initialize test with 256 validators, each slot and each index gets 4 validators.
	validators := make([]*ethpb.Validator, 4*params.BeaconConfig().SlotsPerEpoch)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ActivationEpoch: 0,
			ExitEpoch:       params.BeaconConfig().FarFutureEpoch,
		}
	}
	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		Slot:        2 * params.BeaconConfig().SlotsPerEpoch, // epoch 2
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)
	epoch := primitives.Epoch(1)
	assignments, err := helpers.ProposerAssignments(t.Context(), state, epoch)
	require.NoError(t, err, "Failed to determine Assignments")

	slotsWithProposers := make(map[primitives.Slot]bool)
	for _, slots := range assignments {
		for _, slot := range slots {
			slotsWithProposers[slot] = true
		}
	}
	assert.Equal(t, uint64(params.BeaconConfig().SlotsPerEpoch), uint64(len(slotsWithProposers)), "Unexpected slots")
	startSlot, err := slots.EpochStart(epoch)
	require.NoError(t, err)
	endSlot, err := slots.EpochStart(epoch + 1)
	require.NoError(t, err)
	for i := startSlot; i < endSlot; i++ {
		hasProposer := slotsWithProposers[i]
		assert.Equal(t, true, hasProposer, "Expected every slot in epoch 1 to have a proposer, slot %d did not", i)
	}
}

func TestVerifyAttestationBitfieldLengths_OK(t *testing.T) {
	validators := make([]*ethpb.Validator, 2*params.BeaconConfig().SlotsPerEpoch)
	activeRoots := make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}

	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: activeRoots,
	})
	require.NoError(t, err)

	tests := []struct {
		attestation         *ethpb.Attestation
		stateSlot           primitives.Slot
		verificationFailure bool
	}{
		{
			attestation: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0x05},
				Data: &ethpb.AttestationData{
					CommitteeIndex: 5,
					Target:         &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
			},
			stateSlot: 5,
		},
		{

			attestation: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0x06},
				Data: &ethpb.AttestationData{
					CommitteeIndex: 10,
					Target:         &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
			},
			stateSlot: 10,
		},
		{
			attestation: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0x06},
				Data: &ethpb.AttestationData{
					CommitteeIndex: 20,
					Target:         &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
			},
			stateSlot: 20,
		},
		{
			attestation: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0x06},
				Data: &ethpb.AttestationData{
					CommitteeIndex: 20,
					Target:         &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
			},
			stateSlot: 20,
		},
		{
			attestation: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0xFF, 0xC0, 0x01},
				Data: &ethpb.AttestationData{
					CommitteeIndex: 5,
					Target:         &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
			},
			stateSlot:           5,
			verificationFailure: true,
		},
		{
			attestation: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0xFF, 0x01},
				Data: &ethpb.AttestationData{
					CommitteeIndex: 20,
					Target:         &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
			},
			stateSlot:           20,
			verificationFailure: true,
		},
	}

	for i, tt := range tests {
		helpers.ClearCache()

		require.NoError(t, state.SetSlot(tt.stateSlot))
		att := tt.attestation
		// Verify attesting indices are correct.
		committee, err := helpers.BeaconCommitteeFromState(t.Context(), state, att.GetData().Slot, att.GetData().CommitteeIndex)
		require.NoError(t, err)
		require.NotNil(t, committee)
		err = helpers.VerifyBitfieldLength(att.GetAggregationBits(), uint64(len(committee)))
		if tt.verificationFailure {
			assert.NotNil(t, err, "Verification succeeded when it was supposed to fail")
		} else {
			assert.NoError(t, err, "%d Failed to verify bitfield: %v", i, err)
		}
	}
}

func TestUpdateCommitteeCache_CanUpdate(t *testing.T) {
	helpers.ClearCache()

	validatorCount := params.BeaconConfig().MinGenesisActiveValidatorCount
	validators := make([]*ethpb.Validator, validatorCount)
	indices := make([]primitives.ValidatorIndex, validatorCount)
	for i := primitives.ValidatorIndex(0); uint64(i) < validatorCount; i++ {
		validators[i] = &ethpb.Validator{
			ExitEpoch:        params.BeaconConfig().FarFutureEpoch,
			EffectiveBalance: 1,
		}
		indices[i] = i
	}
	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)
	require.NoError(t, helpers.UpdateCommitteeCache(t.Context(), state, time.CurrentEpoch(state)))

	epoch := primitives.Epoch(0)
	idx := primitives.CommitteeIndex(1)
	seed, err := helpers.Seed(state, epoch, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(t, err)

	indices, err = helpers.CommitteeCache().Committee(t.Context(), params.BeaconConfig().SlotsPerEpoch.Mul(uint64(epoch)), seed, idx)
	require.NoError(t, err)
	assert.Equal(t, params.BeaconConfig().TargetCommitteeSize, uint64(len(indices)), "Did not save correct indices lengths")
}

func TestUpdateCommitteeCache_CanUpdateAcrossEpochs(t *testing.T) {
	helpers.ClearCache()

	validatorCount := params.BeaconConfig().MinGenesisActiveValidatorCount
	validators := make([]*ethpb.Validator, validatorCount)
	indices := make([]primitives.ValidatorIndex, validatorCount)
	for i := primitives.ValidatorIndex(0); uint64(i) < validatorCount; i++ {
		validators[i] = &ethpb.Validator{
			ExitEpoch:        params.BeaconConfig().FarFutureEpoch,
			EffectiveBalance: 1,
		}
		indices[i] = i
	}
	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)
	e := time.CurrentEpoch(state)
	require.NoError(t, helpers.UpdateCommitteeCache(t.Context(), state, e))

	seed, err := helpers.Seed(state, e, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(t, err)
	require.Equal(t, true, helpers.CommitteeCache().HasEntry(string(seed[:])))

	nextSeed, err := helpers.Seed(state, e+1, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(t, err)
	require.Equal(t, false, helpers.CommitteeCache().HasEntry(string(nextSeed[:])))

	require.NoError(t, helpers.UpdateCommitteeCache(t.Context(), state, e+1))

	require.Equal(t, true, helpers.CommitteeCache().HasEntry(string(nextSeed[:])))
}

func TestUpdateCommitteeCache_IsolatedCaches(t *testing.T) {
	helpers.ClearCache()

	validators := make([]*ethpb.Validator, params.BeaconConfig().MinGenesisActiveValidatorCount)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch:        params.BeaconConfig().FarFutureEpoch,
			EffectiveBalance: 1,
		}
	}
	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)
	ctx := helpers.WithIsolatedCaches(t.Context())
	require.NoError(t, helpers.UpdateCommitteeCache(ctx, state, 0))

	seed, err := helpers.Seed(state, 0, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(t, err)
	require.Equal(t, false, helpers.CommitteeCache().HasEntry(string(seed[:])))

	committee, err := helpers.BeaconCommitteeFromCache(ctx, state, 0, 1)
	require.NoError(t, err)
	require.Equal(t, params.BeaconConfig().TargetCommitteeSize, uint64(len(committee)))

	committee, err = helpers.BeaconCommitteeFromCache(t.Context(), state, 0, 1)
	require.NoError(t, err)
	require.Equal(t, 0, len(committee))
}

func TestUpdateCommitteeCache_CommitteeAggregates(t *testing.T) {
	t.Cleanup(helpers.ClearCache)
	ctx := t.Context()
	state, _ := util.DeterministicGenesisState(t, 256)
	seed, err := helpers.Seed(state, 0, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(t, err)
	committee, err := helpers.BeaconCommitteeFromState(ctx, state, 0, 0)
	require.NoError(t, err)
	indices := make([]uint64, len(committee))
	for i, v := range committee {
		indices[i] = uint64(v)
	}
	want, err := state.AggregateKeyFromIndices(indices)
	require.NoError(t, err)

	// cached reads the aggregate of committee 0 at slot 0.
	cached := func(t *testing.T) bls.PublicKey {
		helpers.CommitteeCache().Wg.Wait()
		key, err := helpers.CommitteeCache().CommitteeAggregatePubkey(0, seed, 0)
		require.NoError(t, err)
		return key
	}

	entryWithoutAggregates := func(t *testing.T) {
		helpers.ClearCache()
		_, err := helpers.ActiveValidatorIndices(ctx, state, 0)
		require.NoError(t, err)
		helpers.CommitteeCache().Wg.Wait()
		require.Equal(t, true, helpers.CommitteeCache().HasEntry(string(seed[:])))
		require.Equal(t, true, cached(t) == nil)
	}

	t.Run("update computes aggregates for an entry from the scan", func(t *testing.T) {
		entryWithoutAggregates(t)
		require.NoError(t, helpers.UpdateCommitteeCache(ctx, state, 0))
		require.Equal(t, true, want.Equals(cached(t)))
	})

	t.Run("second update does not recompute", func(t *testing.T) {
		entryWithoutAggregates(t)
		require.NoError(t, helpers.UpdateCommitteeCache(ctx, state, 0))
		before := cached(t)
		require.NotNil(t, before)
		require.NoError(t, helpers.UpdateCommitteeCache(ctx, state, 0))
		require.Equal(t, true, before == cached(t))
	})
}

func BenchmarkComputeCommittee300000_WithPreCache(b *testing.B) {
	validators := make([]*ethpb.Validator, 300000)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}
	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(b, err)

	epoch := time.CurrentEpoch(state)
	indices, err := helpers.ActiveValidatorIndices(b.Context(), state, epoch)
	require.NoError(b, err)
	seed, err := helpers.Seed(state, epoch, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(b, err)

	index := uint64(3)
	_, err = helpers.ComputeCommittee(indices, seed, index, params.BeaconConfig().MaxCommitteesPerSlot)
	if err != nil {
		panic(err)
	}

	for b.Loop() {
		_, err := helpers.ComputeCommittee(indices, seed, index, params.BeaconConfig().MaxCommitteesPerSlot)
		if err != nil {
			panic(err)
		}
	}
}

func BenchmarkComputeCommittee3000000_WithPreCache(b *testing.B) {
	validators := make([]*ethpb.Validator, 3000000)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}
	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(b, err)

	epoch := time.CurrentEpoch(state)
	indices, err := helpers.ActiveValidatorIndices(b.Context(), state, epoch)
	require.NoError(b, err)
	seed, err := helpers.Seed(state, epoch, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(b, err)

	index := uint64(3)
	_, err = helpers.ComputeCommittee(indices, seed, index, params.BeaconConfig().MaxCommitteesPerSlot)
	if err != nil {
		panic(err)
	}

	for b.Loop() {
		_, err := helpers.ComputeCommittee(indices, seed, index, params.BeaconConfig().MaxCommitteesPerSlot)
		if err != nil {
			panic(err)
		}
	}
}

func BenchmarkComputeCommittee128000_WithOutPreCache(b *testing.B) {
	validators := make([]*ethpb.Validator, 128000)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}
	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(b, err)

	epoch := time.CurrentEpoch(state)
	indices, err := helpers.ActiveValidatorIndices(b.Context(), state, epoch)
	require.NoError(b, err)
	seed, err := helpers.Seed(state, epoch, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(b, err)

	i := uint64(0)
	index := uint64(0)

	for b.Loop() {
		i++
		_, err := helpers.ComputeCommittee(indices, seed, index, params.BeaconConfig().MaxCommitteesPerSlot)
		if err != nil {
			panic(err)
		}
		if i < params.BeaconConfig().TargetCommitteeSize {
			index = (index + 1) % params.BeaconConfig().MaxCommitteesPerSlot
			i = 0
		}
	}
}

func BenchmarkComputeCommittee1000000_WithOutCache(b *testing.B) {
	validators := make([]*ethpb.Validator, 1000000)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}
	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(b, err)

	epoch := time.CurrentEpoch(state)
	indices, err := helpers.ActiveValidatorIndices(b.Context(), state, epoch)
	require.NoError(b, err)
	seed, err := helpers.Seed(state, epoch, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(b, err)

	i := uint64(0)
	index := uint64(0)

	for b.Loop() {
		i++
		_, err := helpers.ComputeCommittee(indices, seed, index, params.BeaconConfig().MaxCommitteesPerSlot)
		if err != nil {
			panic(err)
		}
		if i < params.BeaconConfig().TargetCommitteeSize {
			index = (index + 1) % params.BeaconConfig().MaxCommitteesPerSlot
			i = 0
		}
	}
}

func BenchmarkComputeCommittee4000000_WithOutCache(b *testing.B) {
	validators := make([]*ethpb.Validator, 4000000)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}
	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(b, err)

	epoch := time.CurrentEpoch(state)
	indices, err := helpers.ActiveValidatorIndices(b.Context(), state, epoch)
	require.NoError(b, err)
	seed, err := helpers.Seed(state, epoch, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(b, err)

	i := uint64(0)
	index := uint64(0)

	for b.Loop() {
		i++
		_, err := helpers.ComputeCommittee(indices, seed, index, params.BeaconConfig().MaxCommitteesPerSlot)
		if err != nil {
			panic(err)
		}
		if i < params.BeaconConfig().TargetCommitteeSize {
			index = (index + 1) % params.BeaconConfig().MaxCommitteesPerSlot
			i = 0
		}
	}
}

func TestBeaconCommitteeFromState_UpdateCacheForPreviousEpoch(t *testing.T) {
	helpers.ClearCache()
	t.Cleanup(helpers.ClearCache)
	committeeSize := uint64(16)
	validators := make([]*ethpb.Validator, params.BeaconConfig().SlotsPerEpoch.Mul(committeeSize))
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}

	state, err := state_native.New(&ethpb.BeaconState{
		Slot:        params.BeaconConfig().SlotsPerEpoch,
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)
	_, err = helpers.BeaconCommitteeFromState(t.Context(), state, 1 /* previous epoch */, 0)
	require.NoError(t, err)
	// The committee cache is filled in the background.
	helpers.CommitteeCache().Wg.Wait()

	// Verify previous epoch is cached
	seed, err := helpers.Seed(state, 0, params.BeaconConfig().DomainBeaconAttester)
	require.NoError(t, err)
	activeIndices, err := helpers.CommitteeCache().ActiveIndices(t.Context(), seed)
	require.NoError(t, err)
	assert.NotNil(t, activeIndices, "Did not cache active indices")
}

func TestPrecomputeProposerIndices_Ok(t *testing.T) {
	validators := make([]*ethpb.Validator, params.BeaconConfig().MinGenesisActiveValidatorCount)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}

	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)

	indices, err := helpers.ActiveValidatorIndices(t.Context(), state, 0)
	require.NoError(t, err)

	proposerIndices, err := helpers.PrecomputeProposerIndices(state, indices, time.CurrentEpoch(state))
	require.NoError(t, err)

	var wantedProposerIndices []primitives.ValidatorIndex
	seed, err := helpers.Seed(state, 0, params.BeaconConfig().DomainBeaconProposer)
	require.NoError(t, err)
	for i := uint64(0); i < uint64(params.BeaconConfig().SlotsPerEpoch); i++ {
		seedWithSlot := append(seed[:], bytesutil.Bytes8(i)...)
		seedWithSlotHash := hash.Hash(seedWithSlot)
		index, err := helpers.ComputeProposerIndex(state, indices, seedWithSlotHash)
		require.NoError(t, err)
		wantedProposerIndices = append(wantedProposerIndices, index)
	}
	assert.DeepEqual(t, wantedProposerIndices, proposerIndices, "Did not precompute proposer indices correctly")
}

func TestCommitteeIndices(t *testing.T) {
	bitfield := bitfield.NewBitvector4()
	bitfield.SetBitAt(0, true)
	bitfield.SetBitAt(1, true)
	bitfield.SetBitAt(3, true)
	indices := helpers.CommitteeIndices(bitfield)
	assert.DeepEqual(t, []primitives.CommitteeIndex{0, 1, 3}, indices)
}

func TestAttestationCommitteesFromState(t *testing.T) {
	helpers.ClearCache()
	ctx := t.Context()

	validators := make([]*ethpb.Validator, params.BeaconConfig().SlotsPerEpoch.Mul(params.BeaconConfig().TargetCommitteeSize))
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}

	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)

	t.Run("pre-Electra", func(t *testing.T) {
		att := &ethpb.Attestation{Data: &ethpb.AttestationData{CommitteeIndex: 0}}
		committees, err := helpers.AttestationCommitteesFromState(ctx, state, att)
		require.NoError(t, err)
		require.Equal(t, 1, len(committees))
		assert.Equal(t, params.BeaconConfig().TargetCommitteeSize, uint64(len(committees[0])))
	})
	t.Run("post-Electra", func(t *testing.T) {
		bits := primitives.NewAttestationCommitteeBits()
		bits.SetBitAt(0, true)
		bits.SetBitAt(1, true)
		att := &ethpb.AttestationElectra{CommitteeBits: bits, Data: &ethpb.AttestationData{}}
		committees, err := helpers.AttestationCommitteesFromState(ctx, state, att)
		require.NoError(t, err)
		require.Equal(t, 2, len(committees))
		assert.Equal(t, params.BeaconConfig().TargetCommitteeSize, uint64(len(committees[0])))
		assert.Equal(t, params.BeaconConfig().TargetCommitteeSize, uint64(len(committees[1])))
	})
}

func TestAttestationCommitteesFromCache(t *testing.T) {
	ctx := t.Context()

	validators := make([]*ethpb.Validator, params.BeaconConfig().SlotsPerEpoch.Mul(params.BeaconConfig().TargetCommitteeSize))
	for i := range validators {
		validators[i] = &ethpb.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		}
	}

	state, err := state_native.New(&ethpb.BeaconState{
		Validators:  validators,
		RandaoMixes: make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
	})
	require.NoError(t, err)

	t.Run("pre-Electra", func(t *testing.T) {
		helpers.ClearCache()
		att := &ethpb.Attestation{Data: &ethpb.AttestationData{CommitteeIndex: 0}}
		ok, _, err := helpers.AttestationCommitteesFromCache(ctx, state, att)
		require.NoError(t, err)
		require.Equal(t, false, ok)
		require.NoError(t, helpers.UpdateCommitteeCache(ctx, state, 0))
		ok, committees, err := helpers.AttestationCommitteesFromCache(ctx, state, att)
		require.NoError(t, err)
		require.Equal(t, true, ok)
		require.Equal(t, 1, len(committees))
		assert.Equal(t, params.BeaconConfig().TargetCommitteeSize, uint64(len(committees[0])))
	})
	t.Run("post-Electra", func(t *testing.T) {
		helpers.ClearCache()
		bits := primitives.NewAttestationCommitteeBits()
		bits.SetBitAt(0, true)
		bits.SetBitAt(1, true)
		att := &ethpb.AttestationElectra{CommitteeBits: bits, Data: &ethpb.AttestationData{}}
		ok, _, err := helpers.AttestationCommitteesFromCache(ctx, state, att)
		require.NoError(t, err)
		require.Equal(t, false, ok)
		require.NoError(t, helpers.UpdateCommitteeCache(ctx, state, 0))
		ok, committees, err := helpers.AttestationCommitteesFromCache(ctx, state, att)
		require.NoError(t, err)
		require.Equal(t, true, ok)
		require.Equal(t, 2, len(committees))
		assert.Equal(t, params.BeaconConfig().TargetCommitteeSize, uint64(len(committees[0])))
		assert.Equal(t, params.BeaconConfig().TargetCommitteeSize, uint64(len(committees[1])))
	})
}

func TestBeaconCommitteesFromState(t *testing.T) {
	ctx := t.Context()

	params.SetupTestConfigCleanup(t)
	c := params.BeaconConfig().Copy()
	c.MinGenesisActiveValidatorCount = 128
	c.SlotsPerEpoch = 4
	c.TargetCommitteeSize = 16
	params.OverrideBeaconConfig(c)

	state, _ := util.DeterministicGenesisState(t, 256)

	activeCount, err := helpers.ActiveValidatorCount(ctx, state, 0)
	require.NoError(t, err)
	committeesPerSlot := helpers.SlotCommitteeCount(activeCount)
	committees, err := helpers.BeaconCommittees(ctx, state, 0)
	require.NoError(t, err)
	require.Equal(t, committeesPerSlot, uint64(len(committees)))
	for idx := primitives.CommitteeIndex(0); idx < primitives.CommitteeIndex(len(committees)); idx++ {
		committee, err := helpers.BeaconCommitteeFromState(ctx, state, 0, idx)
		require.NoError(t, err)
		assert.DeepEqual(t, committees[idx], committee)
	}
}

func TestBeaconCommitteesFromCache(t *testing.T) {
	ctx := t.Context()

	params.SetupTestConfigCleanup(t)
	c := params.BeaconConfig().Copy()
	c.MinGenesisActiveValidatorCount = 128
	c.SlotsPerEpoch = 4
	c.TargetCommitteeSize = 16
	params.OverrideBeaconConfig(c)

	state, _ := util.DeterministicGenesisState(t, 256)

	activeCount, err := helpers.ActiveValidatorCount(ctx, state, 0)
	require.NoError(t, err)
	committeesPerSlot := helpers.SlotCommitteeCount(activeCount)
	committees, err := helpers.BeaconCommittees(ctx, state, 0)
	require.NoError(t, err)
	require.Equal(t, committeesPerSlot, uint64(len(committees)))

	helpers.ClearCache()
	for idx := primitives.CommitteeIndex(0); idx < primitives.CommitteeIndex(len(committees)); idx++ {
		committee, err := helpers.BeaconCommitteeFromCache(ctx, state, 0, idx)
		require.NoError(t, err)
		assert.Equal(t, 0, len(committee))
	}

	require.NoError(t, helpers.UpdateCommitteeCache(ctx, state, 0))
	for idx := primitives.CommitteeIndex(0); idx < primitives.CommitteeIndex(len(committees)); idx++ {
		committee, err := helpers.BeaconCommitteeFromCache(ctx, state, 0, idx)
		require.NoError(t, err)
		assert.DeepEqual(t, committees[idx], committee)
	}
}

// Regression for #15450
func TestInitializeProposerLookahead_RegressionTest(t *testing.T) {
	ctx := t.Context()

	state, _ := util.DeterministicGenesisState(t, 128)
	// Set some validators to activate in epoch 3 instead of 0
	validators := state.Validators()
	for i := 64; i < 128; i++ {
		validators[i].ActivationEpoch = 3
	}
	require.NoError(t, state.SetValidators(validators))
	require.NoError(t, state.SetSlot(64)) // epoch 2
	epoch := slots.ToEpoch(state.Slot())

	proposerLookahead, err := helpers.InitializeProposerLookahead(ctx, state, epoch)
	require.NoError(t, err)
	slotsPerEpoch := int(params.BeaconConfig().SlotsPerEpoch)
	for epochOffset := range primitives.Epoch(2) {
		targetEpoch := epoch + epochOffset

		activeIndices, err := helpers.ActiveValidatorIndices(ctx, state, targetEpoch)
		require.NoError(t, err)

		expectedProposers, err := helpers.PrecomputeProposerIndices(state, activeIndices, targetEpoch)
		require.NoError(t, err)

		startIdx := int(epochOffset) * slotsPerEpoch
		endIdx := startIdx + slotsPerEpoch
		actualProposers := proposerLookahead[startIdx:endIdx]

		// This assertion would fail with the original bug:
		for i, expected := range expectedProposers {
			require.Equal(t, expected, actualProposers[i],
				"Proposer index mismatch at slot %d in epoch %d", i, targetEpoch)
		}
	}
}

func TestSlotCommitteeCountAtEpoch(t *testing.T) {
	tests := []struct {
		name                 string
		pqForkEpoch          primitives.Epoch
		counts               []uint64
		activeValidatorCount uint64
		epoch                primitives.Epoch
		want                 uint64
	}{
		{
			name:                 "before the PQ fork, capped by MAX_COMMITTEES_PER_SLOT",
			pqForkEpoch:          10,
			counts:               []uint64{16, 8, 4, 2, 1},
			activeValidatorCount: 1 << 20,
			epoch:                9,
			want:                 64,
		},
		{
			name:                 "PQ fork, capped by X_MAX_COMMITTEE_COUNT_PER_SLOT",
			activeValidatorCount: 65_536,
			want:                 8,
		},
		{
			name:                 "PQ fork, below the cap",
			activeValidatorCount: 8_192,
			want:                 2,
		},
		{
			name:                 "PQ fork, at least one committee",
			activeValidatorCount: 100,
			want:                 1,
		},
		{
			name:                 "rotation, last epoch of the first stage",
			counts:               []uint64{8, 4, 2, 1},
			activeValidatorCount: 65_536,
			epoch:                7,
			want:                 8,
		},
		{
			name:                 "rotation, first epoch of the second stage",
			counts:               []uint64{8, 4, 2, 1},
			activeValidatorCount: 65_536,
			epoch:                8,
			want:                 4,
		},
		{
			name:                 "rotation, wrap to the first stage",
			counts:               []uint64{8, 4, 2, 1},
			activeValidatorCount: 65_536,
			epoch:                32,
			want:                 8,
		},
		{
			name:                 "rotation ignores the active validator count",
			counts:               []uint64{8, 4, 2, 1},
			activeValidatorCount: 100,
			epoch:                0,
			want:                 8,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params.SetupTestConfigCleanup(t)
			cfg := params.MainnetConfig().Copy()
			cfg.PQForkEpoch = tt.pqForkEpoch
			cfg.HezeForkEpoch = cfg.FarFutureEpoch
			cfg.XMaxCommitteeCountPerSlot = 8
			cfg.XCommitteeCounts = tt.counts
			params.OverrideBeaconConfig(cfg)

			require.Equal(t, tt.want, helpers.SlotCommitteeCountAtEpoch(tt.activeValidatorCount, tt.epoch))
		})
	}
}

func TestBeaconCommittees_CommitteeCountRotation(t *testing.T) {
	const validatorCount = 256

	ctx := t.Context()

	params.SetupTestConfigCleanup(t)
	cfg := params.MainnetConfig().Copy()
	cfg.SlotsPerEpoch = 4
	cfg.TargetCommitteeSize = 4
	cfg.MinGenesisActiveValidatorCount = validatorCount
	cfg.PQForkEpoch = 0
	cfg.HezeForkEpoch = cfg.FarFutureEpoch
	cfg.XMaxCommitteeCountPerSlot = 8
	cfg.XCommitteeCounts = []uint64{8, 2}
	params.OverrideBeaconConfig(cfg)

	state, _ := util.DeterministicGenesisState(t, validatorCount)

	// A state in the last epoch of the first stage looks ahead into the first epoch of the second stage.
	lastSlotOfStage, err := slots.EpochEnd(params.CommitteeCountStageEpochs - 1)
	require.NoError(t, err)
	require.NoError(t, state.SetSlot(lastSlotOfStage))

	tests := []struct {
		name  string
		epoch primitives.Epoch
		want  uint64
	}{
		{
			name:  "last epoch of the first stage",
			epoch: params.CommitteeCountStageEpochs - 1,
			want:  8,
		},
		{
			name:  "first epoch of the second stage",
			epoch: params.CommitteeCountStageEpochs,
			want:  2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			helpers.ClearCache()

			start, err := slots.EpochStart(tt.epoch)
			require.NoError(t, err)

			// Each validator is in exactly one committee of the epoch, whatever the committee count.
			seen := make(map[primitives.ValidatorIndex]bool, validatorCount)
			for slot := start; slot < start+cfg.SlotsPerEpoch; slot++ {
				committees, err := helpers.BeaconCommittees(ctx, state, slot)
				require.NoError(t, err)
				require.Equal(t, tt.want, uint64(len(committees)))

				for _, committee := range committees {
					for _, index := range committee {
						require.Equal(t, false, seen[index], "validator %d in two committees", index)
						seen[index] = true
					}
				}
			}

			require.Equal(t, validatorCount, len(seen))
		})
	}
}
