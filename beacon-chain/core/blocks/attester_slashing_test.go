package blocks_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	v "github.com/OffchainLabs/prysm/v7/beacon-chain/core/validators"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestSlashableAttestationData_CanSlash(t *testing.T) {
	att1 := util.HydrateAttestationData(&ethpb.AttestationData{
		Target: &ethpb.Checkpoint{Epoch: 1, Root: make([]byte, 32)},
		Source: &ethpb.Checkpoint{Root: bytesutil.PadTo([]byte{'A'}, 32)},
	})
	att2 := util.HydrateAttestationData(&ethpb.AttestationData{
		Target: &ethpb.Checkpoint{Epoch: 1, Root: make([]byte, 32)},
		Source: &ethpb.Checkpoint{Root: bytesutil.PadTo([]byte{'B'}, 32)},
	})
	assert.Equal(t, true, blocks.IsSlashableAttestationData(att1, att2), "Atts should have been slashable")
	att1.Target.Epoch = 4
	att1.Source.Epoch = 2
	att2.Source.Epoch = 3
	assert.Equal(t, true, blocks.IsSlashableAttestationData(att1, att2), "Atts should have been slashable")
}

func TestProcessAttesterSlashings_DataNotSlashable(t *testing.T) {
	slashings := []*ethpb.AttesterSlashing{{
		Attestation_1: util.HydrateIndexedAttestation(&ethpb.IndexedAttestation{}),
		Attestation_2: util.HydrateIndexedAttestation(&ethpb.IndexedAttestation{
			Data: &ethpb.AttestationData{
				Source: &ethpb.Checkpoint{Epoch: 1},
				Target: &ethpb.Checkpoint{Epoch: 1}},
		})}}

	currentSlot := primitives.Slot(0)

	beaconState, err := state_native.New(&ethpb.BeaconState{
		Validators: []*ethpb.Validator{{}},
		Slot:       currentSlot,
	})
	require.NoError(t, err)
	b := util.NewBeaconBlock()
	b.Block = &ethpb.BeaconBlock{
		Body: &ethpb.BeaconBlockBody{
			AttesterSlashings: slashings,
		},
	}
	ss := make([]ethpb.AttSlashing, len(b.Block.Body.AttesterSlashings))
	for i, s := range b.Block.Body.AttesterSlashings {
		ss[i] = s
	}
	_, err = blocks.ProcessAttesterSlashings(t.Context(), beaconState, ss, v.ExitInformation(beaconState))
	assert.ErrorContains(t, "attestations are not slashable", err)
}

func TestProcessAttesterSlashings_IndexedAttestationFailedToVerify(t *testing.T) {
	currentSlot := primitives.Slot(0)

	beaconState, err := state_native.New(&ethpb.BeaconState{
		Validators: []*ethpb.Validator{{}},
		Slot:       currentSlot,
	})
	require.NoError(t, err)

	slashings := []*ethpb.AttesterSlashing{
		{
			Attestation_1: util.HydrateIndexedAttestation(&ethpb.IndexedAttestation{
				Data: &ethpb.AttestationData{
					Source: &ethpb.Checkpoint{Epoch: 1},
				},
				AttestingIndices: make([]uint64, params.BeaconConfig().MaxValidatorsPerCommittee+1),
			}),
			Attestation_2: util.HydrateIndexedAttestation(&ethpb.IndexedAttestation{
				AttestingIndices: make([]uint64, params.BeaconConfig().MaxValidatorsPerCommittee+1),
			}),
		},
	}

	b := util.NewBeaconBlock()
	b.Block = &ethpb.BeaconBlock{
		Body: &ethpb.BeaconBlockBody{
			AttesterSlashings: slashings,
		},
	}

	ss := make([]ethpb.AttSlashing, len(b.Block.Body.AttesterSlashings))
	for i, s := range b.Block.Body.AttesterSlashings {
		ss[i] = s
	}
	_, err = blocks.ProcessAttesterSlashings(t.Context(), beaconState, ss, v.ExitInformation(beaconState))
	assert.ErrorContains(t, "validator indices count exceeds MAX_VALIDATORS_PER_COMMITTEE", err)
}

func TestProcessAttesterSlashings_AppliesCorrectStatus(t *testing.T) {
	statePhase0, keysPhase0 := util.DeterministicGenesisState(t, 100)
	stateAltair, keysAltair := util.DeterministicGenesisStateAltair(t, 100)
	stateBellatrix, keysBellatrix := util.DeterministicGenesisStateBellatrix(t, 100)
	stateCapella, keysCapella := util.DeterministicGenesisStateCapella(t, 100)
	stateDeneb, keysDeneb := util.DeterministicGenesisStateDeneb(t, 100)
	stateElectra, keysElectra := util.DeterministicGenesisStateElectra(t, 100)

	att1Phase0 := util.HydrateIndexedAttestation(&ethpb.IndexedAttestation{
		Data: &ethpb.AttestationData{
			Source: &ethpb.Checkpoint{Epoch: 1},
		},
		AttestingIndices: []uint64{0, 1},
	})
	att2Phase0 := util.HydrateIndexedAttestation(&ethpb.IndexedAttestation{
		AttestingIndices: []uint64{0, 1},
	})
	att1Electra := util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{
		Data: &ethpb.AttestationData{
			Source: &ethpb.Checkpoint{Epoch: 1},
		},
		AttestingIndices: []uint64{0, 1},
	})
	att2Electra := util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{
		AttestingIndices: []uint64{0, 1},
	})

	slashingPhase0 := &ethpb.AttesterSlashing{
		Attestation_1: att1Phase0,
		Attestation_2: att2Phase0,
	}
	slashingElectra := &ethpb.AttesterSlashingElectra{
		Attestation_1: att1Electra,
		Attestation_2: att2Electra,
	}

	type testCase struct {
		name           string
		st             state.BeaconState
		keys           []bls.SecretKey
		att1           ethpb.IndexedAtt
		att2           ethpb.IndexedAtt
		slashing       ethpb.AttSlashing
		slashedBalance uint64
	}

	testCases := []testCase{
		{
			name:           "phase0",
			st:             statePhase0,
			keys:           keysPhase0,
			att1:           att1Phase0,
			att2:           att2Phase0,
			slashing:       slashingPhase0,
			slashedBalance: 31750000000,
		},
		{
			name:           "altair",
			st:             stateAltair,
			keys:           keysAltair,
			att1:           att1Phase0,
			att2:           att2Phase0,
			slashing:       slashingPhase0,
			slashedBalance: 31500000000,
		},
		{
			name:           "bellatrix",
			st:             stateBellatrix,
			keys:           keysBellatrix,
			att1:           att1Phase0,
			att2:           att2Phase0,
			slashing:       slashingPhase0,
			slashedBalance: 31000000000,
		},
		{
			name:           "capella",
			st:             stateCapella,
			keys:           keysCapella,
			att1:           att1Phase0,
			att2:           att2Phase0,
			slashing:       slashingPhase0,
			slashedBalance: 31000000000,
		},
		{
			name:           "deneb",
			st:             stateDeneb,
			keys:           keysDeneb,
			att1:           att1Phase0,
			att2:           att2Phase0,
			slashing:       slashingPhase0,
			slashedBalance: 31000000000,
		},
		{
			name:           "electra",
			st:             stateElectra,
			keys:           keysElectra,
			att1:           att1Electra,
			att2:           att2Electra,
			slashing:       slashingElectra,
			slashedBalance: 31992187500,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			for _, vv := range tc.st.Validators() {
				vv.WithdrawableEpoch = primitives.Epoch(params.BeaconConfig().SlotsPerEpoch)
			}

			domain, err := signing.Domain(tc.st.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, tc.st.GenesisValidatorsRoot())
			require.NoError(t, err)
			signingRoot, err := signing.ComputeSigningRoot(tc.att1.GetData(), domain)
			assert.NoError(t, err, "Could not get signing root of beacon block header")
			sig0 := tc.keys[0].Sign(signingRoot[:])
			sig1 := tc.keys[1].Sign(signingRoot[:])
			aggregateSig := bls.AggregateSignatures([]bls.Signature{sig0, sig1})

			if tc.att1.Version() >= version.Electra {
				tc.att1.(*ethpb.IndexedAttestationElectra).Signature = aggregateSig.Marshal()
			} else {
				tc.att1.(*ethpb.IndexedAttestation).Signature = aggregateSig.Marshal()
			}

			signingRoot, err = signing.ComputeSigningRoot(tc.att2.GetData(), domain)
			assert.NoError(t, err, "Could not get signing root of beacon block header")
			sig0 = tc.keys[0].Sign(signingRoot[:])
			sig1 = tc.keys[1].Sign(signingRoot[:])
			aggregateSig = bls.AggregateSignatures([]bls.Signature{sig0, sig1})

			if tc.att2.Version() >= version.Electra {
				tc.att2.(*ethpb.IndexedAttestationElectra).Signature = aggregateSig.Marshal()
			} else {
				tc.att2.(*ethpb.IndexedAttestation).Signature = aggregateSig.Marshal()
			}

			currentSlot := 2 * params.BeaconConfig().SlotsPerEpoch
			require.NoError(t, tc.st.SetSlot(currentSlot))

			// Verify that ProcessAttesterSlashingsNoVerify and ProcessAttesterSlashings have the same outcome.
			stNoVerify := tc.st.Copy()
			newStateNoVerify, err := blocks.ProcessAttesterSlashingsNoVerify(t.Context(), stNoVerify, []ethpb.AttSlashing{tc.slashing}, v.ExitInformation(stNoVerify))
			require.NoError(t, err)
			sszNoVerify, err := newStateNoVerify.MarshalSSZ()
			require.NoError(t, err)
			newState, err := blocks.ProcessAttesterSlashings(t.Context(), tc.st, []ethpb.AttSlashing{tc.slashing}, v.ExitInformation(tc.st))
			require.NoError(t, err)
			ssz, err := newState.MarshalSSZ()
			require.NoError(t, err)
			assert.DeepEqual(t, sszNoVerify, ssz, "States resulting from ProcessAttesterSlashingsNoVerify and ProcessAttesterSlashings are not equal")

			newRegistry := newState.Validators()

			// Given the intersection of slashable indices is [1], only validator
			// at index 1 should be slashed and exited. We confirm this below.
			if newRegistry[1].ExitEpoch != tc.st.Validators()[1].ExitEpoch {
				t.Errorf(
					`
			Expected validator at index 1's exit epoch to match
			%d, received %d instead
			`,
					tc.st.Validators()[1].ExitEpoch,
					newRegistry[1].ExitEpoch,
				)
			}

			require.Equal(t, tc.slashedBalance, newState.Balances()[1])
			require.Equal(t, uint64(32000000000), newState.Balances()[2])
		})
	}
}

func TestProcessAttesterSlashings_GloasClearsBuilderPendingPayments(t *testing.T) {
	st, keys := util.DeterministicGenesisStateGloas(t, 100)
	for _, vv := range st.Validators() {
		vv.WithdrawableEpoch = primitives.Epoch(params.BeaconConfig().SlotsPerEpoch)
	}
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	payment := func(proposer primitives.ValidatorIndex) *ethpb.BuilderPendingPayment {
		return &ethpb.BuilderPendingPayment{
			Withdrawal:    &ethpb.BuilderPendingWithdrawal{FeeRecipient: bytes.Repeat([]byte{0x02}, 20), Amount: 5},
			ProposerIndex: proposer,
		}
	}
	require.NoError(t, st.SetBuilderPendingPayment(2, payment(1)))
	require.NoError(t, st.SetBuilderPendingPayment(slotsPerEpoch+7, payment(1)))
	require.NoError(t, st.SetBuilderPendingPayment(9, payment(5)))

	att1 := util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{
		Data:             &ethpb.AttestationData{Source: &ethpb.Checkpoint{Epoch: 1}},
		AttestingIndices: []uint64{0, 1},
	})
	att2 := util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{AttestingIndices: []uint64{0, 1}})
	domain, err := signing.Domain(st.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	for _, att := range []*ethpb.IndexedAttestationElectra{att1, att2} {
		signingRoot, err := signing.ComputeSigningRoot(att.Data, domain)
		require.NoError(t, err)
		att.Signature = bls.AggregateSignatures([]bls.Signature{keys[0].Sign(signingRoot[:]), keys[1].Sign(signingRoot[:])}).Marshal()
	}
	require.NoError(t, st.SetSlot(2*slotsPerEpoch))

	slashing := &ethpb.AttesterSlashingElectra{Attestation_1: att1, Attestation_2: att2}
	newState, err := blocks.ProcessAttesterSlashings(t.Context(), st, []ethpb.AttSlashing{slashing}, v.ExitInformation(st))
	require.NoError(t, err)

	got, err := newState.BuilderPendingPayments()
	require.NoError(t, err)
	for _, i := range []primitives.Slot{2, slotsPerEpoch + 7} {
		require.Equal(t, primitives.Gwei(0), got[i].Withdrawal.Amount)
		require.Equal(t, primitives.ValidatorIndex(0), got[i].ProposerIndex)
	}
	require.Equal(t, primitives.Gwei(5), got[9].Withdrawal.Amount)
	require.Equal(t, primitives.ValidatorIndex(5), got[9].ProposerIndex)
}

func TestProcessAttesterSlashing_ExitEpochGetsUpdated(t *testing.T) {
	st, keys := util.DeterministicGenesisStateElectra(t, 8)
	bal, err := helpers.TotalActiveBalance(t.Context(), st)
	require.NoError(t, err)
	perEpochChurn := helpers.ActivationExitChurnLimit(primitives.Gwei(bal))
	vals := st.Validators()

	// We set the total effective balance of slashed validators
	// higher than the churn limit for a single epoch.
	vals[0].EffectiveBalance = uint64(perEpochChurn / 3)
	vals[1].EffectiveBalance = uint64(perEpochChurn / 3)
	vals[2].EffectiveBalance = uint64(perEpochChurn / 3)
	vals[3].EffectiveBalance = uint64(perEpochChurn / 3)
	require.NoError(t, st.SetValidators(vals))
	// The total active balance changed, so drop the cached value.
	helpers.ClearCache()

	sl1att1 := util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{
		Data: &ethpb.AttestationData{
			Source: &ethpb.Checkpoint{Epoch: 1},
		},
		AttestingIndices: []uint64{0, 1},
	})
	sl1att2 := util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{
		AttestingIndices: []uint64{0, 1},
	})
	slashing1 := &ethpb.AttesterSlashingElectra{
		Attestation_1: sl1att1,
		Attestation_2: sl1att2,
	}
	sl2att1 := util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{
		Data: &ethpb.AttestationData{
			Source: &ethpb.Checkpoint{Epoch: 1},
		},
		AttestingIndices: []uint64{2, 3},
	})
	sl2att2 := util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{
		AttestingIndices: []uint64{2, 3},
	})
	slashing2 := &ethpb.AttesterSlashingElectra{
		Attestation_1: sl2att1,
		Attestation_2: sl2att2,
	}

	domain, err := signing.Domain(st.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	require.NoError(t, err)

	signingRoot, err := signing.ComputeSigningRoot(sl1att1.GetData(), domain)
	assert.NoError(t, err, "Could not get signing root of beacon block header")
	sig0 := keys[0].Sign(signingRoot[:])
	sig1 := keys[1].Sign(signingRoot[:])
	aggregateSig := bls.AggregateSignatures([]bls.Signature{sig0, sig1})
	sl1att1.Signature = aggregateSig.Marshal()

	signingRoot, err = signing.ComputeSigningRoot(sl1att2.GetData(), domain)
	assert.NoError(t, err, "Could not get signing root of beacon block header")
	sig0 = keys[0].Sign(signingRoot[:])
	sig1 = keys[1].Sign(signingRoot[:])
	aggregateSig = bls.AggregateSignatures([]bls.Signature{sig0, sig1})
	sl1att2.Signature = aggregateSig.Marshal()

	signingRoot, err = signing.ComputeSigningRoot(sl2att1.GetData(), domain)
	assert.NoError(t, err, "Could not get signing root of beacon block header")
	sig0 = keys[2].Sign(signingRoot[:])
	sig1 = keys[3].Sign(signingRoot[:])
	aggregateSig = bls.AggregateSignatures([]bls.Signature{sig0, sig1})
	sl2att1.Signature = aggregateSig.Marshal()

	signingRoot, err = signing.ComputeSigningRoot(sl2att2.GetData(), domain)
	assert.NoError(t, err, "Could not get signing root of beacon block header")
	sig0 = keys[2].Sign(signingRoot[:])
	sig1 = keys[3].Sign(signingRoot[:])
	aggregateSig = bls.AggregateSignatures([]bls.Signature{sig0, sig1})
	sl2att2.Signature = aggregateSig.Marshal()

	st, err = blocks.ProcessAttesterSlashings(t.Context(), st, []ethpb.AttSlashing{slashing1, slashing2}, nil /* post-Electra */)
	require.NoError(t, err)
	earliestExitEpoch, err := st.EarliestExitEpoch()
	require.NoError(t, err)
	assert.Equal(t, primitives.Epoch(6), earliestExitEpoch)
	val, err := st.ValidatorAtIndexReadOnly(3)
	require.NoError(t, err)
	assert.Equal(t, primitives.Epoch(6), val.ExitEpoch())
}

func TestHasRejectedAttesterSlashing(t *testing.T) {
	slashing := func(indices1, indices2 []uint64) *ethpb.AttesterSlashingElectra {
		return &ethpb.AttesterSlashingElectra{
			Attestation_1: util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{AttestingIndices: indices1}),
			Attestation_2: util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{AttestingIndices: indices2}),
		}
	}
	gloas := func(t *testing.T, slashings ...*ethpb.AttesterSlashingElectra) interfaces.ReadOnlyBeaconBlock {
		b := util.NewBeaconBlockGloas()
		for _, s := range slashings {
			b.Block.Body.AttesterSlashings = append(b.Block.Body.AttesterSlashings, ethpb.AttesterSlashingElectraToGloas(s))
		}
		wsb, err := consensusblocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
		return wsb.Block()
	}
	fulu := func(t *testing.T, slashings ...*ethpb.AttesterSlashingElectra) interfaces.ReadOnlyBeaconBlock {
		b := util.NewBeaconBlockFulu()
		b.Block.Body.AttesterSlashings = slashings
		wsb, err := consensusblocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
		return wsb.Block()
	}
	single := slashing([]uint64{7}, []uint64{7})
	disjoint := slashing([]uint64{7}, []uint64{8})
	firstDouble := slashing([]uint64{7, 8}, []uint64{7})
	secondDouble := slashing([]uint64{7}, []uint64{7, 8})
	overlap := slashing([]uint64{1, 2, 7}, []uint64{7, 8, 9})
	double := slashing([]uint64{7, 8}, []uint64{7, 8})
	empty := slashing(nil, nil)
	missing := &ethpb.AttesterSlashingElectra{Attestation_1: single.Attestation_1}

	tests := []struct {
		name     string
		block    func(*testing.T, ...*ethpb.AttesterSlashingElectra) interfaces.ReadOnlyBeaconBlock
		slashing []*ethpb.AttesterSlashingElectra
		disabled bool
		want     bool
	}{
		{name: "gloas without slashings", block: gloas},
		{name: "gloas one index in each attestation", block: gloas, slashing: []*ethpb.AttesterSlashingElectra{single}},
		{name: "gloas one index in each attestation for different validators", block: gloas, slashing: []*ethpb.AttesterSlashingElectra{disjoint}},
		{name: "gloas two indices in the first attestation", block: gloas, slashing: []*ethpb.AttesterSlashingElectra{firstDouble}, want: true},
		{name: "gloas two indices in the second attestation", block: gloas, slashing: []*ethpb.AttesterSlashingElectra{secondDouble}, want: true},
		{name: "gloas one validator in the intersection of larger attestations", block: gloas, slashing: []*ethpb.AttesterSlashingElectra{overlap}, want: true},
		{name: "gloas two indices in each attestation", block: gloas, slashing: []*ethpb.AttesterSlashingElectra{double}, want: true},
		{name: "gloas no indices", block: gloas, slashing: []*ethpb.AttesterSlashingElectra{empty}, want: true},
		{name: "gloas missing attestation", block: gloas, slashing: []*ethpb.AttesterSlashingElectra{missing}, want: true},
		{name: "gloas second of two slashings has two indices", block: gloas, slashing: []*ethpb.AttesterSlashingElectra{single, double}, want: true},
		{name: "fulu two indices in each attestation", block: fulu, slashing: []*ethpb.AttesterSlashingElectra{double}},
		{name: "gloas two indices in each attestation with the feature disabled", disabled: true, block: gloas, slashing: []*ethpb.AttesterSlashingElectra{double}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetCfg := features.InitWithReset(&features.Flags{RejectAttesterSlashings: !tt.disabled})
			defer resetCfg()
			require.Equal(t, tt.want, blocks.HasRejectedAttesterSlashing(tt.block(t, tt.slashing...)))
		})
	}
}
