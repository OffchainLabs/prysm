package eth_test

import (
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	v1alpha1 "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"google.golang.org/protobuf/proto"
)

var (
	_ v1alpha1.Att         = (*v1alpha1.AttestationIzar)(nil)
	_ v1alpha1.Att         = (*v1alpha1.SingleAttestationIzar)(nil)
	_ v1alpha1.IndexedAtt  = (*v1alpha1.IndexedAttestationIzar)(nil)
	_ v1alpha1.AttSlashing = (*v1alpha1.AttesterSlashingIzar)(nil)
)

func attestationDataIzar() *v1alpha1.AttestationData {
	return &v1alpha1.AttestationData{
		Slot:            1,
		BeaconBlockRoot: bytes(32),
		Source:          &v1alpha1.Checkpoint{Epoch: 2, Root: bytes(32)},
		Target:          &v1alpha1.Checkpoint{Epoch: 3, Root: bytes(32)},
	}
}

func executionRequestsIzar() *enginev1.ExecutionRequestsIzar {
	return &enginev1.ExecutionRequestsIzar{
		Deposits:              []*enginev1.DepositRequest{{Pubkey: bytes(48), WithdrawalCredentials: bytes(32), Amount: 1, Signature: bytes(96), Index: 2}},
		Withdrawals:           []*enginev1.WithdrawalRequest{{SourceAddress: bytes(20), ValidatorPubkey: bytes(48), Amount: 3}},
		Consolidations:        []*enginev1.ConsolidationRequest{{SourceAddress: bytes(20), SourcePubkey: bytes(48), TargetPubkey: bytes(48)}},
		LegacyBuilderDeposits: []*enginev1.BuilderDepositRequest{{Pubkey: bytes(48), WithdrawalCredentials: bytes(32), Amount: 4, Signature: bytes(96)}},
		BuilderExits:          []*enginev1.BuilderExitRequest{{SourceAddress: bytes(20), Pubkey: bytes(48)}},
		ValidatorPqRegistrations: []*enginev1.ValidatorPQRegistrationRequest{
			{SourceAddress: bytes(20), ValidatorPubkey: bytes(48), PqData: bytes(80), SweepThreshold: bytes(2)},
		},
		BuilderPqRegistrations: []*enginev1.BuilderPQRegistrationRequest{
			{SourceAddress: bytes(20), BuilderPubkey: bytes(48), PqData: bytes(40)},
		},
		ValidatorDeposits: []*enginev1.ValidatorDepositRequest{
			{Pubkey: bytes(40), VrfRoot: bytes(40), ExecutionAddress: bytes(20), MaxEffectiveBalance: 5, Amount: 6},
		},
		BuilderDeposits: []*enginev1.BuilderDepositRequestIzar{{Pubkey: bytes(40), ExecutionAddress: bytes(20), Amount: 7}},
	}
}

func signedBeaconBlockIzar() *v1alpha1.SignedBeaconBlockIzar {
	header := func() *v1alpha1.SignedBeaconBlockHeaderIzar {
		return &v1alpha1.SignedBeaconBlockHeaderIzar{
			Header:    &v1alpha1.BeaconBlockHeader{Slot: 1, ProposerIndex: 2, ParentRoot: bytes(32), StateRoot: bytes(32), BodyRoot: bytes(32)},
			Signature: bytes(fieldparams.XMSSSignatureLength),
		}
	}
	indexed := func() *v1alpha1.IndexedAttestationIzar {
		return &v1alpha1.IndexedAttestationIzar{
			AttestingIndices: []uint64{1, 2},
			Data:             attestationDataIzar(),
			Signatures:       [][]byte{bytes(fieldparams.XMSSSignatureLength), bytes(fieldparams.XMSSSignatureLength)},
		}
	}
	committeeBits := primitives.NewAttestationCommitteeBits()
	committeeBits.SetBitAt(1, true)
	randao := make([][]byte, 33)
	for i := range randao {
		randao[i] = bytes(40)
	}
	return &v1alpha1.SignedBeaconBlockIzar{
		Block: &v1alpha1.BeaconBlockIzar{
			Slot:          1,
			ProposerIndex: 2,
			ParentRoot:    bytes(32),
			StateRoot:     bytes(32),
			Body: &v1alpha1.BeaconBlockBodyIzar{
				RandaoReveal:      randao,
				Graffiti:          bytes(32),
				ProposerSlashings: []*v1alpha1.ProposerSlashingIzar{{Header_1: header(), Header_2: header()}},
				AttesterSlashings: []*v1alpha1.AttesterSlashingIzar{{Attestation_1: indexed(), Attestation_2: indexed()}},
				Attestations: []*v1alpha1.AttestationIzar{{
					AggregationBits: bitfield.Bitlist{0b1011},
					Data:            attestationDataIzar(),
					Signatures:      [][]byte{bytes(fieldparams.XMSSSignatureLength), bytes(fieldparams.XMSSSignatureLength)},
					CommitteeBits:   committeeBits,
				}},
				SignedExecutionPayloadBid: &v1alpha1.SignedExecutionPayloadBidIzar{
					Message: &v1alpha1.ExecutionPayloadBid{
						ParentBlockHash:       bytes(32),
						ParentBlockRoot:       bytes(32),
						BlockHash:             bytes(32),
						PrevRandao:            bytes(32),
						FeeRecipient:          bytes(20),
						ExecutionRequestsRoot: bytes(32),
					},
					Signature: bytes(fieldparams.XMSSSignatureLength),
				},
				ParentExecutionRequests: executionRequestsIzar(),
			},
		},
		Signature: bytes(fieldparams.XMSSSignatureLength),
	}
}

func TestCopyExecutionRequestsIzar(t *testing.T) {
	assert.Equal(t, true, v1alpha1.CopyExecutionRequestsIzar(nil) == nil)

	requests := executionRequestsIzar()
	got := v1alpha1.CopyExecutionRequestsIzar(requests)
	assert.Equal(t, true, proto.Equal(requests, got))

	got.LegacyBuilderDeposits[0].Pubkey[0]++
	got.ValidatorPqRegistrations[0].PqData[0]++
	got.ValidatorDeposits[0].VrfRoot[0]++
	got.BuilderDeposits[0].Pubkey[0]++
	assert.Equal(t, true, proto.Equal(requests, v1alpha1.CopyExecutionRequestsIzar(requests)))
	assert.NotEqual(t, requests.LegacyBuilderDeposits[0].Pubkey[0], got.LegacyBuilderDeposits[0].Pubkey[0])
	assert.NotEqual(t, requests.ValidatorPqRegistrations[0].PqData[0], got.ValidatorPqRegistrations[0].PqData[0])
	assert.NotEqual(t, requests.ValidatorDeposits[0].VrfRoot[0], got.ValidatorDeposits[0].VrfRoot[0])
	assert.NotEqual(t, requests.BuilderDeposits[0].Pubkey[0], got.BuilderDeposits[0].Pubkey[0])
}

func TestCopySignedBeaconBlockIzar(t *testing.T) {
	assert.Equal(t, true, v1alpha1.CopySignedBeaconBlockIzar(nil) == nil)

	blk := signedBeaconBlockIzar()
	got := v1alpha1.CopySignedBeaconBlockIzar(blk)
	assert.Equal(t, true, proto.Equal(blk, got))

	got.Signature[0]++
	got.Block.Body.RandaoReveal[0][0]++
	got.Block.Body.Attestations[0].Signatures[1][0]++
	got.Block.Body.AttesterSlashings[0].Attestation_2.AttestingIndices[0]++
	got.Block.Body.ProposerSlashings[0].Header_1.Signature[0]++
	got.Block.Body.SignedExecutionPayloadBid.Signature[0]++
	got.Block.Body.ParentExecutionRequests.ValidatorDeposits[0].Pubkey[0]++
	assert.Equal(t, true, proto.Equal(blk, v1alpha1.CopySignedBeaconBlockIzar(blk)))
	assert.NotEqual(t, blk.Signature[0], got.Signature[0])
	assert.NotEqual(t, blk.Block.Body.RandaoReveal[0][0], got.Block.Body.RandaoReveal[0][0])
	assert.NotEqual(t, blk.Block.Body.Attestations[0].Signatures[1][0], got.Block.Body.Attestations[0].Signatures[1][0])
	assert.NotEqual(t, blk.Block.Body.AttesterSlashings[0].Attestation_2.AttestingIndices[0], got.Block.Body.AttesterSlashings[0].Attestation_2.AttestingIndices[0])
	assert.NotEqual(t, blk.Block.Body.ProposerSlashings[0].Header_1.Signature[0], got.Block.Body.ProposerSlashings[0].Header_1.Signature[0])
	assert.NotEqual(t, blk.Block.Body.SignedExecutionPayloadBid.Signature[0], got.Block.Body.SignedExecutionPayloadBid.Signature[0])
	assert.NotEqual(t, blk.Block.Body.ParentExecutionRequests.ValidatorDeposits[0].Pubkey[0], got.Block.Body.ParentExecutionRequests.ValidatorDeposits[0].Pubkey[0])
}

func TestSignedBeaconBlockIzar_SSZRoundTrip(t *testing.T) {
	blk := signedBeaconBlockIzar()
	enc, err := blk.MarshalSSZ()
	require.NoError(t, err)
	got := &v1alpha1.SignedBeaconBlockIzar{}
	require.NoError(t, got.UnmarshalSSZ(enc))
	want, err := blk.HashTreeRoot()
	require.NoError(t, err)
	root, err := got.HashTreeRoot()
	require.NoError(t, err)
	assert.Equal(t, want, root)
}

func TestAttestationIzar_Signatures(t *testing.T) {
	sigs := [][]byte{bytes(fieldparams.XMSSSignatureLength), bytes(fieldparams.XMSSSignatureLength), bytes(fieldparams.XMSSSignatureLength)}
	att := &v1alpha1.AttestationIzar{Data: attestationDataIzar(), Signatures: sigs}
	joined := att.GetSignature()
	assert.Equal(t, 3*fieldparams.XMSSSignatureLength, len(joined))

	other := &v1alpha1.AttestationIzar{}
	other.SetSignature(joined)
	assert.DeepEqual(t, sigs, other.Signatures)
	assert.DeepEqual(t, joined, (&v1alpha1.IndexedAttestationIzar{Signatures: sigs}).GetSignature())
	assert.Equal(t, 0, len((*v1alpha1.AttestationIzar)(nil).GetSignature()))
}

func TestAttestationIzar_Interface(t *testing.T) {
	committeeBits := primitives.NewAttestationCommitteeBits()
	committeeBits.SetBitAt(2, true)
	att := &v1alpha1.AttestationIzar{AggregationBits: bitfield.Bitlist{0b1011}, Data: attestationDataIzar(), CommitteeBits: committeeBits}
	assert.Equal(t, version.Izar, att.Version())
	assert.Equal(t, false, att.IsSingle())
	assert.Equal(t, true, att.IsAggregated())
	assert.Equal(t, primitives.CommitteeIndex(2), att.GetCommitteeIndex())
	assert.Equal(t, true, (&v1alpha1.AttestationIzar{}).IsNil())

	single := &v1alpha1.SingleAttestationIzar{CommitteeId: 3, AttesterIndex: 9, Data: attestationDataIzar(), Signature: bytes(fieldparams.XMSSSignatureLength)}
	assert.Equal(t, version.Izar, single.Version())
	assert.Equal(t, true, single.IsSingle())
	assert.Equal(t, false, single.IsAggregated())
	assert.Equal(t, primitives.CommitteeIndex(3), single.GetCommitteeIndex())
	assert.Equal(t, primitives.ValidatorIndex(9), single.GetAttestingIndex())
	assert.DeepEqual(t, []int{3}, single.CommitteeBitsVal().BitIndices())
	assert.Equal(t, true, proto.Equal(single, single.Clone()))
}
