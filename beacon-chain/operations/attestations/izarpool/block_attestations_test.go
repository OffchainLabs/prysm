package izarpool

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/attestation"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

const (
	packValidators = 256
	packSlot       = primitives.Slot(2*32 + 5)
)

func span(from, to primitives.ValidatorIndex) []primitives.ValidatorIndex {
	indices := make([]primitives.ValidatorIndex, 0, to-from)
	for i := from; i < to; i++ {
		indices = append(indices, i)
	}
	return indices
}

// A state at slot 69 of epoch 2 where every slot has four committees of two, the orbit is 128 to 255 in epoch 1 and 192 to 255 in epoch 2.
func packState(t *testing.T, options ...func(*ethpb.BeaconStateIzar)) state.BeaconState {
	helpers.ClearCache()
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.TargetCommitteeSize = 2
	params.OverrideBeaconConfig(cfg)

	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(packValidators, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = packSlot
		s.LatestBlockHeader.Slot = packSlot - 1
		for i := range uint64(packSlot) {
			s.BlockRoots[i][0] = byte(i + 1)
		}
		s.AttestingSets[0] = &ethpb.AttestingSet{Epoch: 3}
		s.AttestingSets[1] = &ethpb.AttestingSet{Epoch: 1, Core: span(0, 128), Orbit: span(128, 256), OrbitCandidateCount: 128}
		s.AttestingSets[2] = &ethpb.AttestingSet{Epoch: 2, Core: span(0, 192), Orbit: span(192, 256), OrbitCandidateCount: 64}
		s.PreviousJustifiedCheckpoint = &ethpb.Checkpoint{Epoch: 0, Root: make([]byte, 32)}
		s.CurrentJustifiedCheckpoint = &ethpb.Checkpoint{Epoch: 1, Root: slices.Repeat([]byte{0x11}, 32)}
		for _, option := range options {
			option(s)
		}
		return nil
	})
	require.NoError(t, err)
	return st
}

func packData(t *testing.T, st state.BeaconState, slot primitives.Slot) *ethpb.AttestationData {
	epoch := primitives.Epoch(slot / params.BeaconConfig().SlotsPerEpoch)
	head, err := helpers.BlockRootAtSlot(st, slot)
	require.NoError(t, err)
	target, err := helpers.BlockRoot(st, epoch)
	require.NoError(t, err)
	source := st.CurrentJustifiedCheckpoint()
	if epoch == 1 {
		source = st.PreviousJustifiedCheckpoint()
	}
	return &ethpb.AttestationData{
		Slot:            slot,
		BeaconBlockRoot: head,
		Source:          source,
		Target:          &ethpb.Checkpoint{Epoch: epoch, Root: target},
	}
}

func packCommittee(t *testing.T, st state.BeaconState, slot primitives.Slot, index primitives.CommitteeIndex) []primitives.ValidatorIndex {
	committee, err := helpers.BeaconCommitteeFromState(t.Context(), st, slot, index)
	require.NoError(t, err)
	require.Equal(t, 2, len(committee))
	return committee
}

func packSignature(attester primitives.ValidatorIndex, tag byte) []byte {
	sig := make([]byte, fieldparams.XMSSSignatureLength)
	binary.LittleEndian.PutUint64(sig, uint64(attester))
	sig[8] = tag
	return sig
}

func packSingle(data *ethpb.AttestationData, committee primitives.CommitteeIndex, attester primitives.ValidatorIndex) *ethpb.SingleAttestationIzar {
	return &ethpb.SingleAttestationIzar{CommitteeId: committee, AttesterIndex: attester, Data: data, Signature: packSignature(attester, 0)}
}

func packed(t *testing.T, st state.BeaconState, singles ...*ethpb.SingleAttestationIzar) []*ethpb.AttestationIzar {
	atts, err := BlockAttestations(t.Context(), st, singles)
	require.NoError(t, err)
	out := make([]*ethpb.AttestationIzar, len(atts))
	for i, att := range atts {
		require.NoError(t, blocks.VerifyAttestationNoVerifySignature(t.Context(), st, att))
		out[i] = att.(*ethpb.AttestationIzar)
	}
	require.NoError(t, izar.VerifyAttestationSignatureCount(atts))
	require.NoError(t, izar.VerifyOrbitAttestationSignatureCount(t.Context(), st, atts))
	return out
}

func packedAttesters(t *testing.T, st state.BeaconState, att *ethpb.AttestationIzar) []primitives.ValidatorIndex {
	committees, err := helpers.AttestationCommitteesFromState(t.Context(), st, att)
	require.NoError(t, err)
	indices, err := attestation.AttestingIndices(att, committees...)
	require.NoError(t, err)
	attesters := make([]primitives.ValidatorIndex, len(indices))
	for i, index := range indices {
		attesters[i] = primitives.ValidatorIndex(index)
	}
	return attesters
}

func requirePacked(t *testing.T, st state.BeaconState, att *ethpb.AttestationIzar, data *ethpb.AttestationData, committees []int, attesters ...primitives.ValidatorIndex) {
	slices.Sort(attesters)
	require.DeepEqual(t, data, att.Data)
	require.DeepEqual(t, committees, att.CommitteeBits.BitIndices())
	require.Equal(t, uint64(2*len(committees)), att.AggregationBits.Len())
	require.DeepEqual(t, attesters, packedAttesters(t, st, att))
	sigs := make([][]byte, len(attesters))
	for i, attester := range attesters {
		sigs[i] = packSignature(attester, 0)
	}
	require.DeepEqual(t, sigs, att.Signatures)
}

func TestBlockAttestations_OneAttestationPerData(t *testing.T) {
	st := packState(t)
	newest := packData(t, st, packSlot-1)
	wrongHead := packData(t, st, packSlot-1)
	wrongHead.BeaconBlockRoot = slices.Repeat([]byte{0xee}, 32)
	older := packData(t, st, packSlot-2)
	c0, c1, c2, c3 := packCommittee(t, st, packSlot-1, 0), packCommittee(t, st, packSlot-1, 1), packCommittee(t, st, packSlot-1, 2), packCommittee(t, st, packSlot-1, 3)
	olderCommittee := packCommittee(t, st, packSlot-2, 3)

	atts := packed(t, st,
		packSingle(older, 3, olderCommittee[1]),
		packSingle(wrongHead, 3, c3[0]),
		packSingle(newest, 2, c2[1]),
		packSingle(older, 3, olderCommittee[0]),
		packSingle(newest, 0, c0[0]),
		packSingle(newest, 1, c1[1]),
		packSingle(newest, 2, c2[0]),
		packSingle(newest, 0, c0[1]),
	)

	require.Equal(t, 3, len(atts))
	requirePacked(t, st, atts[0], wrongHead, []int{3}, c3[0])
	requirePacked(t, st, atts[1], newest, []int{0, 1, 2}, c0[0], c0[1], c1[1], c2[0], c2[1])
	requirePacked(t, st, atts[2], older, []int{3}, olderCommittee[0], olderCommittee[1])
	require.Equal(t, false, atts[1].AggregationBits.BitAt(2))
	require.Equal(t, true, atts[1].AggregationBits.BitAt(3))
}

func TestBlockAttestations_SkipsWhatABlockCannotInclude(t *testing.T) {
	const (
		sourceFlag = 1 << 0
		targetFlag = 1 << 1
		headFlag   = 1 << 2
	)
	tests := []struct {
		name   string
		option func(*ethpb.BeaconStateIzar)
		single func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar
	}{
		{
			name: "target epoch older than the previous epoch",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				data := packData(t, st, 5)
				data.Source = st.PreviousJustifiedCheckpoint()
				return packSingle(data, 0, valid.AttesterIndex)
			},
		},
		{
			name: "target epoch after the current epoch",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				valid.Data.Slot, valid.Data.Target.Epoch = 96, 3
				return valid
			},
		},
		{
			name: "target epoch is not the epoch of the slot",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				valid.Data.Target.Epoch = 1
				valid.Data.Source = st.PreviousJustifiedCheckpoint()
				return valid
			},
		},
		{
			name: "inclusion delay not met",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				valid.Data.Slot = packSlot
				return valid
			},
		},
		{
			name: "data index of two",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				valid.Data.BeaconBlockRoot = slices.Repeat([]byte{0xee}, 32)
				valid.Data.CommitteeIndex = 2
				return valid
			},
		},
		{
			name: "same slot vote for a full payload",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				valid.Data.CommitteeIndex = 1
				return valid
			},
		},
		{
			name: "source is not the justified checkpoint of the target epoch",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				valid.Data.Source = st.PreviousJustifiedCheckpoint()
				return valid
			},
		},
		{
			name: "previous epoch vote with the current justified checkpoint",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				data := packData(t, st, 60)
				data.Source = st.CurrentJustifiedCheckpoint()
				return packSingle(data, 0, packCommittee(t, st, 60, 0)[0])
			},
		},
		{
			name: "committee index out of range",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				// Without the bound, committee four of a slot reads as committee zero of the next slot.
				return packSingle(packData(t, st, packSlot-2), 4, valid.AttesterIndex)
			},
		},
		{
			name: "attester of another committee",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				valid.CommitteeId = 1
				return valid
			},
		},
		{
			name: "attester outside the registry",
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				valid.AttesterIndex = packValidators
				return valid
			},
		},
		{
			name: "attester already holds every flag the vote sets",
			option: func(s *ethpb.BeaconStateIzar) {
				for i := range s.CurrentEpochParticipation {
					s.CurrentEpochParticipation[i] = sourceFlag | targetFlag | headFlag
				}
			},
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				return valid
			},
		},
		{
			name: "late vote from an attester with the source and target flags",
			option: func(s *ethpb.BeaconStateIzar) {
				for i := range s.CurrentEpochParticipation {
					s.CurrentEpochParticipation[i] = sourceFlag | targetFlag
				}
			},
			single: func(t *testing.T, st state.BeaconState, valid *ethpb.SingleAttestationIzar) *ethpb.SingleAttestationIzar {
				return packSingle(packData(t, st, packSlot-2), 0, packCommittee(t, st, packSlot-2, 0)[0])
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var options []func(*ethpb.BeaconStateIzar)
			if tt.option != nil {
				options = append(options, tt.option)
			}
			st := packState(t, options...)
			valid := packSingle(packData(t, st, packSlot-1), 0, packCommittee(t, st, packSlot-1, 0)[0])
			require.Equal(t, 0, len(packed(t, st, tt.single(t, st, valid))))
		})
	}
}

func TestBlockAttestations_VoteThatSetsANewFlagIsIncluded(t *testing.T) {
	st := packState(t, func(s *ethpb.BeaconStateIzar) {
		for i := range s.CurrentEpochParticipation {
			s.CurrentEpochParticipation[i] = 0b011
		}
		for i := range s.PreviousEpochParticipation {
			s.PreviousEpochParticipation[i] = 0b001
		}
	})
	timely := packData(t, st, packSlot-1)
	previous := packData(t, st, 60)
	attester, previousAttester := packCommittee(t, st, packSlot-1, 0)[0], packCommittee(t, st, 60, 2)[1]

	atts := packed(t, st, packSingle(previous, 2, previousAttester), packSingle(timely, 0, attester))
	require.Equal(t, 2, len(atts))
	requirePacked(t, st, atts[0], timely, []int{0}, attester)
	requirePacked(t, st, atts[1], previous, []int{2}, previousAttester)
}

func TestBlockAttestations_KeepsTheFirstVoteOfAnAttester(t *testing.T) {
	st := packState(t)
	data := packData(t, st, packSlot-1)
	attester := packCommittee(t, st, packSlot-1, 0)[0]
	second := packSingle(data, 0, attester)
	second.Signature = packSignature(attester, 1)

	atts := packed(t, st, packSingle(data, 0, attester), second)
	require.Equal(t, 1, len(atts))
	requirePacked(t, st, atts[0], data, []int{0}, attester)
}

func packLimits(t *testing.T, st state.BeaconState, signatures, orbit, attestations uint64) {
	cfg := params.BeaconConfig().Copy()
	cfg.MaxAttestationSignaturesPerBlock = signatures
	cfg.MaxOrbitAttestationSignaturesPerBlock = orbit
	cfg.MaxAttestationsIzar = attestations
	params.OverrideBeaconConfig(cfg)
}

// Every attester of a slot, the core before the orbit.
func packSlotVotes(t *testing.T, st state.BeaconState, data *ethpb.AttestationData) (core, orbit []*ethpb.SingleAttestationIzar) {
	set, err := st.AttestingSet(data.Target.Epoch)
	require.NoError(t, err)
	for ci := range primitives.CommitteeIndex(4) {
		for _, attester := range packCommittee(t, st, data.Slot, ci) {
			single := packSingle(data, ci, attester)
			if _, ok := slices.BinarySearch(set.Orbit, attester); ok {
				orbit = append(orbit, single)
			} else {
				core = append(core, single)
			}
		}
	}
	return core, orbit
}

func TestBlockAttestations_SignatureLimit(t *testing.T) {
	st := packState(t)
	packLimits(t, st, 3, 3, 8)
	newest, older := packData(t, st, packSlot-1), packData(t, st, packSlot-2)
	core, orbit := packSlotVotes(t, st, newest)
	votes := append(core, orbit...)
	require.Equal(t, 8, len(votes))
	olderVote := packSingle(older, 0, packCommittee(t, st, packSlot-2, 0)[0])

	atts := packed(t, st, append([]*ethpb.SingleAttestationIzar{olderVote}, votes...)...)
	require.Equal(t, 1, len(atts))
	require.DeepEqual(t, newest, atts[0].Data)
	want := []primitives.ValidatorIndex{votes[0].AttesterIndex, votes[1].AttesterIndex, votes[2].AttesterIndex}
	slices.Sort(want)
	require.DeepEqual(t, want, packedAttesters(t, st, atts[0]))

	atts = packed(t, st, votes[0], olderVote, votes[1])
	require.Equal(t, 2, len(atts))
	require.Equal(t, 2, len(atts[0].Signatures))
	require.Equal(t, 1, len(atts[1].Signatures))
}

func TestBlockAttestations_OrbitSignatureLimit(t *testing.T) {
	st := packState(t)
	packLimits(t, st, 100, 1, 8)
	var core, orbit []*ethpb.SingleAttestationIzar
	for slot := packSlot - 1; len(core) < 2 || len(orbit) < 2; slot-- {
		c, o := packSlotVotes(t, st, packData(t, st, slot))
		core, orbit = append(core, c...), append(orbit, o...)
	}

	atts := packed(t, st, orbit[0], orbit[1], core[0], core[1])
	var attesters []primitives.ValidatorIndex
	for _, att := range atts {
		attesters = append(attesters, packedAttesters(t, st, att)...)
	}
	want := []primitives.ValidatorIndex{orbit[0].AttesterIndex, core[0].AttesterIndex, core[1].AttesterIndex}
	slices.Sort(want)
	slices.Sort(attesters)
	require.DeepEqual(t, want, attesters)
}

func TestBlockAttestations_OrbitOfTheTargetEpoch(t *testing.T) {
	st := packState(t)
	packLimits(t, st, 100, 0, 8)
	var previousOrbit, currentCore *ethpb.SingleAttestationIzar
	for slot := primitives.Slot(63); previousOrbit == nil; slot-- {
		_, orbit := packSlotVotes(t, st, packData(t, st, slot))
		for _, single := range orbit {
			if single.AttesterIndex < 192 {
				previousOrbit = single
			}
		}
	}
	for slot := packSlot - 1; currentCore == nil; slot-- {
		core, _ := packSlotVotes(t, st, packData(t, st, slot))
		for _, single := range core {
			if single.AttesterIndex >= 128 {
				currentCore = single
			}
		}
	}

	atts := packed(t, st, previousOrbit, currentCore)
	require.Equal(t, 1, len(atts))
	requirePacked(t, st, atts[0], currentCore.Data, []int{int(currentCore.CommitteeId)}, currentCore.AttesterIndex)
}

func TestBlockAttestations_AttestationLimit(t *testing.T) {
	st := packState(t)
	packLimits(t, st, 100, 100, 1)
	newest, older := packData(t, st, packSlot-1), packData(t, st, packSlot-2)
	committee := packCommittee(t, st, packSlot-1, 0)
	invalid := packData(t, st, packSlot-1)
	invalid.CommitteeIndex = 1

	atts := packed(t, st,
		packSingle(invalid, 0, committee[0]),
		packSingle(newest, 0, committee[0]),
		packSingle(older, 0, packCommittee(t, st, packSlot-2, 0)[0]),
		packSingle(newest, 0, committee[1]),
	)
	require.Equal(t, 1, len(atts))
	requirePacked(t, st, atts[0], newest, []int{0}, committee[0], committee[1])
}

func TestBlockAttestations_LeavesTheInputOrder(t *testing.T) {
	st := packState(t)
	older := packSingle(packData(t, st, packSlot-2), 0, packCommittee(t, st, packSlot-2, 0)[0])
	newest := packSingle(packData(t, st, packSlot-1), 0, packCommittee(t, st, packSlot-1, 0)[0])
	singles := []*ethpb.SingleAttestationIzar{older, newest}

	_, err := BlockAttestations(t.Context(), st, singles)
	require.NoError(t, err)
	require.Equal(t, older, singles[0])
	require.Equal(t, newest, singles[1])
}
