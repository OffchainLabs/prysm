package izar_test

import (
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestVerifyIndexedAttestationSignature(t *testing.T) {
	first, second := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(2, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = testSlot
		s.Validators[0].PublicKey = first.Pubkey
		s.Validators[1].PublicKey = second.Pubkey
		return nil
	})
	require.NoError(t, err)

	data := &ethpb.AttestationData{
		Slot:            testSlot,
		BeaconBlockRoot: make([]byte, fieldparams.RootLength),
		Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
	}
	domain, err := signing.Domain(st.Fork(), data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(data, domain)
	require.NoError(t, err)
	firstSig, secondSig := first.Sign(t, signingRoot), second.Sign(t, signingRoot)

	tests := []struct {
		name    string
		indices []uint64
		sigs    [][]byte
		err     string
	}{
		{name: "one signature per attester", indices: []uint64{0, 1}, sigs: [][]byte{firstSig, secondSig}},
		{name: "signatures out of index order", indices: []uint64{0, 1}, sigs: [][]byte{secondSig, firstSig}, err: "attester 0"},
		{name: "one signature short", indices: []uint64{0, 1}, sigs: [][]byte{firstSig}, err: "1 signatures for 2 attesters"},
		{name: "one signature extra", indices: []uint64{0}, sigs: [][]byte{firstSig, secondSig}, err: "2 signatures for 1 attesters"},
		{name: "unknown attester", indices: []uint64{0, 2}, sigs: [][]byte{firstSig, secondSig}, err: "attester 2 is not a validator"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := izar.VerifyIndexedAttestationSignature(st, &ethpb.IndexedAttestationIzar{AttestingIndices: tt.indices, Data: data, Signatures: tt.sigs})
			if tt.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, tt.err, err)
		})
	}
}

func TestVerifyAttestationSignatureCount(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.MaxAttestationSignaturesPerBlock = 5
	params.OverrideBeaconConfig(cfg)

	three := bitfield.NewBitlist(4)
	three.SetBitAt(0, true)
	three.SetBitAt(1, true)
	three.SetBitAt(3, true)
	two := bitfield.NewBitlist(4)
	two.SetBitAt(1, true)
	two.SetBitAt(2, true)

	require.NoError(t, izar.VerifyAttestationSignatureCount(nil))
	require.NoError(t, izar.VerifyAttestationSignatureCount([]ethpb.Att{
		&ethpb.AttestationIzar{AggregationBits: three},
		&ethpb.AttestationIzar{AggregationBits: two},
	}))
	err := izar.VerifyAttestationSignatureCount([]ethpb.Att{
		&ethpb.AttestationIzar{AggregationBits: three},
		&ethpb.AttestationIzar{AggregationBits: three},
	})
	require.ErrorContains(t, "block has 6 attestation signatures, the limit is 5", err)
}

func TestVerifyOrbitAttestationSignatureCount(t *testing.T) {
	helpers.ClearCache()
	params.SetupTestConfigCleanup(t)
	const epoch = primitives.Epoch(2)
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	core := make([]primitives.ValidatorIndex, 96)
	for i := range core {
		core[i] = primitives.ValidatorIndex(i)
	}
	orbit := []primitives.ValidatorIndex{100, 101, 110, 127}
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(128, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = slotsPerEpoch.Mul(uint64(epoch))
		s.AttestingSets[epoch] = &ethpb.AttestingSet{Epoch: epoch, Core: core, Orbit: orbit, OrbitCandidateCount: 32}
		return nil
	})
	require.NoError(t, err)

	// One full attestation per slot carries every orbit validator of the epoch exactly once.
	var atts []ethpb.Att
	for slot := st.Slot(); slot < st.Slot()+slotsPerEpoch; slot++ {
		committees, err := helpers.BeaconCommittees(t.Context(), st, slot)
		require.NoError(t, err)
		require.Equal(t, 1, len(committees))
		bits := bitfield.NewBitlist(uint64(len(committees[0])))
		for i := range committees[0] {
			bits.SetBitAt(uint64(i), true)
		}
		committeeBits := bitfield.NewBitvector64()
		committeeBits.SetBitAt(0, true)
		atts = append(atts, &ethpb.AttestationIzar{
			AggregationBits: bits,
			CommitteeBits:   committeeBits,
			Data:            &ethpb.AttestationData{Slot: slot, Target: &ethpb.Checkpoint{Epoch: epoch}},
		})
	}

	cfg := params.BeaconConfig().Copy()
	cfg.MaxOrbitAttestationSignaturesPerBlock = uint64(len(orbit))
	params.OverrideBeaconConfig(cfg)
	require.NoError(t, izar.VerifyOrbitAttestationSignatureCount(t.Context(), st, atts))

	cfg = params.BeaconConfig().Copy()
	cfg.MaxOrbitAttestationSignaturesPerBlock = uint64(len(orbit)) - 1
	params.OverrideBeaconConfig(cfg)
	err = izar.VerifyOrbitAttestationSignatureCount(t.Context(), st, atts)
	require.ErrorContains(t, "block has 4 orbit attestation signatures, the limit is 3", err)
}

func TestVerifySingleAttestationSignature(t *testing.T) {
	first, second := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(2, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = testSlot
		s.Validators[0].PublicKey = first.Pubkey
		s.Validators[1].PublicKey = second.Pubkey
		return nil
	})
	require.NoError(t, err)

	target := primitives.Epoch(testSlot / params.BeaconConfig().SlotsPerEpoch)
	data := &ethpb.AttestationData{
		Slot:            testSlot,
		BeaconBlockRoot: make([]byte, fieldparams.RootLength),
		Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		Target:          &ethpb.Checkpoint{Epoch: target, Root: make([]byte, fieldparams.RootLength)},
	}
	sign := func(key xmsstest.Key, domainType [4]byte, epoch primitives.Epoch) []byte {
		domain, err := signing.Domain(st.Fork(), epoch, domainType, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		root, err := signing.ComputeSigningRoot(data, domain)
		require.NoError(t, err)
		return key.Sign(t, root)
	}
	cfg := params.BeaconConfig()
	good := sign(first, cfg.DomainBeaconAttester, target)

	tests := []struct {
		name     string
		attester primitives.ValidatorIndex
		sig      []byte
		err      string
	}{
		{name: "signed by the attester", attester: 0, sig: good},
		{name: "signed by another validator", attester: 1, sig: good, err: "signature"},
		{name: "signed over another domain", attester: 0, sig: sign(first, cfg.DomainBeaconProposer, target), err: "signature"},
		{name: "unknown attester", attester: 2, sig: good, err: "attester 2 is not a validator"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := izar.VerifySingleAttestationSignature(st, &ethpb.SingleAttestationIzar{AttesterIndex: tt.attester, Data: data, Signature: tt.sig})
			if tt.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, tt.err, err)
		})
	}
}
