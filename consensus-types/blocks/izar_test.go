package blocks

import (
	"bytes"
	"testing"

	bitfield "github.com/OffchainLabs/go-bitfield"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	pb "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"google.golang.org/protobuf/proto"
)

const vrfProofNodeCount = 33

func xmssSignature(fill byte) []byte {
	return bytes.Repeat([]byte{fill}, fieldparams.XMSSSignatureLength)
}

func hydrateIndexedAttestationIzar(slot primitives.Slot) *eth.IndexedAttestationIzar {
	return &eth.IndexedAttestationIzar{
		AttestingIndices: []uint64{1, 2},
		Data: &eth.AttestationData{
			Slot:            slot,
			BeaconBlockRoot: bytes.Repeat([]byte{0x31}, fieldparams.RootLength),
			Source:          &eth.Checkpoint{Root: bytes.Repeat([]byte{0x32}, fieldparams.RootLength)},
			Target:          &eth.Checkpoint{Root: bytes.Repeat([]byte{0x33}, fieldparams.RootLength)},
		},
		Signatures: [][]byte{xmssSignature(0x34), xmssSignature(0x35)},
	}
}

func hydrateSignedBeaconBlockHeaderIzar(fill byte) *eth.SignedBeaconBlockHeaderIzar {
	return &eth.SignedBeaconBlockHeaderIzar{
		Header: &eth.BeaconBlockHeader{
			Slot:       3,
			ParentRoot: bytes.Repeat([]byte{fill}, fieldparams.RootLength),
			StateRoot:  bytes.Repeat([]byte{fill}, fieldparams.RootLength),
			BodyRoot:   bytes.Repeat([]byte{fill}, fieldparams.RootLength),
		},
		Signature: xmssSignature(fill),
	}
}

func hydrateSignedBeaconBlockIzar() *eth.SignedBeaconBlockIzar {
	proof := make([][]byte, vrfProofNodeCount)
	for i := range proof {
		proof[i] = bytes.Repeat([]byte{byte(i + 1)}, fieldparams.VRFNodeLength)
	}
	aggregationBits := bitfield.NewBitlist(2)
	aggregationBits.SetBitAt(0, true)
	committeeBits := primitives.NewAttestationCommitteeBits()
	committeeBits.SetBitAt(0, true)

	return &eth.SignedBeaconBlockIzar{
		Block: &eth.BeaconBlockIzar{
			Slot:          7,
			ProposerIndex: 11,
			ParentRoot:    bytes.Repeat([]byte{0x01}, fieldparams.RootLength),
			StateRoot:     bytes.Repeat([]byte{0x02}, fieldparams.RootLength),
			Body: &eth.BeaconBlockBodyIzar{
				RandaoReveal: proof,
				Graffiti:     bytes.Repeat([]byte{0x03}, fieldparams.RootLength),
				ProposerSlashings: []*eth.ProposerSlashingIzar{{
					Header_1: hydrateSignedBeaconBlockHeaderIzar(0x11),
					Header_2: hydrateSignedBeaconBlockHeaderIzar(0x12),
				}},
				AttesterSlashings: []*eth.AttesterSlashingIzar{{
					Attestation_1: hydrateIndexedAttestationIzar(4),
					Attestation_2: hydrateIndexedAttestationIzar(5),
				}},
				Attestations: []*eth.AttestationIzar{{
					AggregationBits: aggregationBits,
					Data:            hydrateIndexedAttestationIzar(6).Data,
					Signatures:      [][]byte{xmssSignature(0x36)},
					CommitteeBits:   committeeBits,
				}},
				SignedExecutionPayloadBid: &eth.SignedExecutionPayloadBidIzar{
					Message: &eth.ExecutionPayloadBid{
						ParentBlockHash:       bytes.Repeat([]byte{0x41}, fieldparams.RootLength),
						ParentBlockRoot:       bytes.Repeat([]byte{0x42}, fieldparams.RootLength),
						BlockHash:             bytes.Repeat([]byte{0x43}, fieldparams.RootLength),
						PrevRandao:            bytes.Repeat([]byte{0x44}, fieldparams.RootLength),
						FeeRecipient:          bytes.Repeat([]byte{0x45}, 20),
						BlobKzgCommitments:    [][]byte{bytes.Repeat([]byte{0x46}, fieldparams.BLSPubkeyLength)},
						ExecutionRequestsRoot: bytes.Repeat([]byte{0x47}, fieldparams.RootLength),
					},
					Signature: xmssSignature(0x48),
				},
				ParentExecutionRequests: &pb.ExecutionRequestsIzar{
					ValidatorDeposits: []*pb.ValidatorDepositRequest{{
						Pubkey:              bytes.Repeat([]byte{0x51}, fieldparams.XMSSPubkeyLength),
						VrfRoot:             bytes.Repeat([]byte{0x52}, fieldparams.VRFNodeLength),
						ExecutionAddress:    bytes.Repeat([]byte{0x53}, 20),
						MaxEffectiveBalance: 32_000_000_000,
						Amount:              32_000_000_000,
					}},
				},
			},
		},
		Signature: xmssSignature(0x61),
	}
}

func TestSignedBeaconBlockIzar_RoundTrip(t *testing.T) {
	want := hydrateSignedBeaconBlockIzar()
	wantSSZ, err := want.MarshalSSZ()
	require.NoError(t, err)
	wantRoot, err := want.Block.HashTreeRoot()
	require.NoError(t, err)
	wantBodyRoot, err := want.Block.Body.HashTreeRoot()
	require.NoError(t, err)

	sb, err := NewSignedBeaconBlock(want)
	require.NoError(t, err)
	require.Equal(t, version.Izar, sb.Version())
	require.Equal(t, version.Izar, sb.Block().Version())
	require.Equal(t, version.Izar, sb.Block().Body().Version())
	require.Equal(t, false, sb.IsBlinded())
	require.DeepEqual(t, want.Signature, sb.XMSSSignature())
	require.Equal(t, [fieldparams.BLSSignatureLength]byte{}, sb.Signature())

	got, err := sb.Proto()
	require.NoError(t, err)
	require.Equal(t, true, proto.Equal(want, got))

	gotSSZ, err := sb.MarshalSSZ()
	require.NoError(t, err)
	require.DeepEqual(t, wantSSZ, gotSSZ)
	require.Equal(t, len(wantSSZ), sb.SizeSSZ())

	gotRoot, err := sb.Block().HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, wantRoot, gotRoot)
	gotBodyRoot, err := sb.Block().Body().HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, wantBodyRoot, gotBodyRoot)

	decoded := &SignedBeaconBlock{version: version.Izar}
	require.NoError(t, decoded.UnmarshalSSZ(wantSSZ))
	decodedProto, err := decoded.Proto()
	require.NoError(t, err)
	require.Equal(t, true, proto.Equal(want, decodedProto))

	blockSSZ, err := want.Block.MarshalSSZ()
	require.NoError(t, err)
	decodedBlock := &BeaconBlock{version: version.Izar}
	require.NoError(t, decodedBlock.UnmarshalSSZ(blockSSZ))
	decodedRoot, err := decodedBlock.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, wantRoot, decodedRoot)

	generic, err := sb.PbGenericBlock()
	require.NoError(t, err)
	fromGeneric, err := NewSignedBeaconBlock(generic.Block)
	require.NoError(t, err)
	fromGenericProto, err := fromGeneric.Proto()
	require.NoError(t, err)
	require.Equal(t, true, proto.Equal(want, fromGenericProto))

	unsigned, err := NewBeaconBlock(&eth.GenericBeaconBlock_Izar{Izar: want.Block})
	require.NoError(t, err)
	rebuilt, err := BuildSignedBeaconBlock(unsigned, want.Signature)
	require.NoError(t, err)
	rebuiltProto, err := rebuilt.Proto()
	require.NoError(t, err)
	require.Equal(t, true, proto.Equal(want, rebuiltProto))
}

func TestSignedBeaconBlockIzar_Copy(t *testing.T) {
	want := hydrateSignedBeaconBlockIzar()
	sb, err := NewSignedBeaconBlock(want)
	require.NoError(t, err)
	cp, err := sb.Copy()
	require.NoError(t, err)

	want.Signature[0]++
	want.Block.Body.RandaoReveal[0][0]++
	want.Block.Body.Attestations[0].Signatures[0][0]++
	want.Block.Body.SignedExecutionPayloadBid.Signature[0]++
	want.Block.Body.ParentExecutionRequests.ValidatorDeposits[0].Amount++

	got, err := cp.Proto()
	require.NoError(t, err)
	require.Equal(t, true, proto.Equal(hydrateSignedBeaconBlockIzar(), got))
}

func TestBeaconBlockBodyIzar_Getters(t *testing.T) {
	want := hydrateSignedBeaconBlockIzar()
	sb, err := NewSignedBeaconBlock(want)
	require.NoError(t, err)
	body := sb.Block().Body()

	proof, err := body.VRFProof()
	require.NoError(t, err)
	require.DeepEqual(t, bytes.Join(want.Block.Body.RandaoReveal, nil), proof)

	proposerSlashings, err := body.ProposerSlashingsIzar()
	require.NoError(t, err)
	require.DeepEqual(t, want.Block.Body.ProposerSlashings, proposerSlashings)

	attesterSlashings := body.AttesterSlashings()
	require.Equal(t, 1, len(attesterSlashings))
	require.Equal(t, version.Izar, attesterSlashings[0].Version())

	atts := body.Attestations()
	require.Equal(t, 1, len(atts))
	require.Equal(t, version.Izar, atts[0].Version())

	requests, err := body.ParentExecutionRequestsIzar()
	require.NoError(t, err)
	require.Equal(t, true, proto.Equal(want.Block.Body.ParentExecutionRequests, requests))

	signedBid, err := body.SignedExecutionPayloadBid()
	require.NoError(t, err)
	require.DeepEqual(t, want.Block.Body.SignedExecutionPayloadBid.Signature, signedBid.XMSSSignature())
	require.Equal(t, [fieldparams.BLSSignatureLength]byte{}, signedBid.Signature())
	wantBidRoot, err := want.Block.Body.SignedExecutionPayloadBid.HashTreeRoot()
	require.NoError(t, err)
	gotBidRoot, err := signedBid.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, wantBidRoot, gotBidRoot)
	require.Equal(t, [32]byte(want.Block.Body.SignedExecutionPayloadBid.Message.BlockHash), signedBid.Bid().BlockHash())

	commitments, err := body.BlobKzgCommitments()
	require.NoError(t, err)
	require.DeepEqual(t, want.Block.Body.SignedExecutionPayloadBid.Message.BlobKzgCommitments, commitments)

	_, err = body.SyncAggregate()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)
	_, err = body.BLSToExecutionChanges()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)
	_, err = body.PayloadAttestations()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)
	_, err = body.Execution()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)
	_, err = body.ExecutionRequests()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)
	_, err = body.ParentExecutionRequests()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)
	_, err = body.ParentExecutionRequestsHeze()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)
	_, err = sb.Header()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)
}

func TestBeaconBlockBodyIzar_GettersUnsupportedBeforeIzar(t *testing.T) {
	body, err := NewBeaconBlockBody(hydrateBeaconBlockBodyHeze())
	require.NoError(t, err)
	_, err = body.VRFProof()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)
	_, err = body.ProposerSlashingsIzar()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)
	_, err = body.ParentExecutionRequestsIzar()
	require.ErrorIs(t, err, consensus_types.ErrUnsupportedField)

	sb := newTestSignedBeaconBlock(version.Heze)
	require.ErrorIs(t, sb.SetProposerSlashingsIzar(nil), consensus_types.ErrUnsupportedField)
	require.ErrorIs(t, sb.SetParentExecutionRequestsIzar(&pb.ExecutionRequestsIzar{}), consensus_types.ErrUnsupportedField)
}

func TestSignedBeaconBlockIzar_Setters(t *testing.T) {
	want := hydrateSignedBeaconBlockIzar()
	body := want.Block.Body
	sb := newTestSignedBeaconBlock(version.Izar)

	sb.SetSlot(want.Block.Slot)
	sb.SetProposerIndex(want.Block.ProposerIndex)
	sb.SetParentRoot(want.Block.ParentRoot)
	sb.SetStateRoot(want.Block.StateRoot)
	sb.SetGraffiti(body.Graffiti)
	sb.SetSignature(want.Signature)
	sb.SetRandaoReveal(bytes.Join(body.RandaoReveal, nil))
	require.NoError(t, sb.SetProposerSlashingsIzar(body.ProposerSlashings))
	require.NoError(t, sb.SetAttesterSlashings([]eth.AttSlashing{body.AttesterSlashings[0]}))
	require.NoError(t, sb.SetAttestations([]eth.Att{body.Attestations[0]}))
	require.NoError(t, sb.SetParentExecutionRequestsIzar(body.ParentExecutionRequests))
	bid, err := WrappedROSignedExecutionPayloadBidIzar(body.SignedExecutionPayloadBid)
	require.NoError(t, err)
	require.NoError(t, sb.SetSignedExecutionPayloadBid(bid))

	got, err := sb.Proto()
	require.NoError(t, err)
	require.Equal(t, true, proto.Equal(want, got))

	t.Run("rejects earlier fork operations", func(t *testing.T) {
		require.ErrorContains(t, "is not *eth.AttestationIzar", sb.SetAttestations([]eth.Att{&eth.AttestationGloas{}}))
		require.ErrorContains(t, "is not *eth.AttesterSlashingIzar", sb.SetAttesterSlashings([]eth.AttSlashing{&eth.AttesterSlashingGloas{}}))
		blsBid, err := WrappedROSignedExecutionPayloadBid(hydrateBeaconBlockBodyGloas().SignedExecutionPayloadBid)
		require.NoError(t, err)
		require.ErrorContains(t, "unsupported signed execution payload bid type", sb.SetSignedExecutionPayloadBid(blsBid))
	})

	t.Run("rejects removed fields", func(t *testing.T) {
		require.ErrorIs(t, sb.SetSyncAggregate(&eth.SyncAggregate{}), consensus_types.ErrUnsupportedField)
		require.ErrorIs(t, sb.SetBLSToExecutionChanges(nil), consensus_types.ErrUnsupportedField)
		require.ErrorIs(t, sb.SetPayloadAttestations(nil), consensus_types.ErrUnsupportedField)
		require.ErrorIs(t, sb.SetParentExecutionRequests(&pb.ExecutionRequestsGloas{}), consensus_types.ErrUnsupportedField)
		require.ErrorIs(t, sb.SetParentExecutionRequestsHeze(&pb.ExecutionRequestsHeze{}), consensus_types.ErrUnsupportedField)
	})

	t.Run("earlier fork block rejects an Izar bid", func(t *testing.T) {
		gloas := newTestSignedBeaconBlock(version.Gloas)
		require.ErrorContains(t, "unsupported signed execution payload bid type", gloas.SetSignedExecutionPayloadBid(bid))
	})
}

func TestWrappedROSignedExecutionPayloadBidIzar(t *testing.T) {
	valid := func() *eth.SignedExecutionPayloadBidIzar {
		return hydrateSignedBeaconBlockIzar().Block.Body.SignedExecutionPayloadBid
	}
	_, err := WrappedROSignedExecutionPayloadBidIzar(valid())
	require.NoError(t, err)

	tests := map[string]func(*eth.SignedExecutionPayloadBidIzar){
		"bls sized signature": func(s *eth.SignedExecutionPayloadBidIzar) { s.Signature = s.Signature[:fieldparams.BLSSignatureLength] },
		"message":             func(s *eth.SignedExecutionPayloadBidIzar) { s.Message = nil },
		"block hash":          func(s *eth.SignedExecutionPayloadBidIzar) { s.Message.BlockHash = nil },
	}
	for name, breakIt := range tests {
		t.Run(name, func(t *testing.T) {
			s := valid()
			breakIt(s)
			_, err := WrappedROSignedExecutionPayloadBidIzar(s)
			require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
		})
	}
	_, err = WrappedROSignedExecutionPayloadBidIzar(nil)
	require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
}
