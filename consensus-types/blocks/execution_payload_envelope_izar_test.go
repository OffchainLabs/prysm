package blocks_test

import (
	"bytes"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"google.golang.org/protobuf/proto"
)

func validExecutionPayloadEnvelopeIzar() *ethpb.ExecutionPayloadEnvelopeIzar {
	gloas := validExecutionPayloadEnvelope()
	return &ethpb.ExecutionPayloadEnvelopeIzar{
		Payload: gloas.Payload,
		ExecutionRequests: &enginev1.ExecutionRequestsIzar{
			BuilderExits: []*enginev1.BuilderExitRequest{{
				SourceAddress: bytes.Repeat([]byte{0x31}, 20),
				Pubkey:        bytes.Repeat([]byte{0x32}, 48),
			}},
			ValidatorDeposits: []*enginev1.ValidatorDepositRequest{{
				Pubkey:              bytes.Repeat([]byte{0x41}, fieldparams.XMSSPubkeyLength),
				VrfRoot:             bytes.Repeat([]byte{0x42}, fieldparams.VRFNodeLength),
				ExecutionAddress:    bytes.Repeat([]byte{0x43}, 20),
				MaxEffectiveBalance: 32_000_000_000,
				Amount:              32_000_000_000,
			}},
		},
		BuilderIndex:          gloas.BuilderIndex,
		BeaconBlockRoot:       gloas.BeaconBlockRoot,
		ParentBeaconBlockRoot: gloas.ParentBeaconBlockRoot,
	}
}

func TestExecutionPayloadEnvelope_Izar(t *testing.T) {
	msg := validExecutionPayloadEnvelopeIzar()
	env, err := blocks.WrappedROExecutionPayloadEnvelope(msg)
	require.NoError(t, err)
	require.Equal(t, version.Izar, env.Version())

	requests, ok := env.ExecutionRequests().(*enginev1.ExecutionRequestsIzar)
	require.Equal(t, true, ok)
	require.Equal(t, 1, len(requests.ValidatorDeposits))
	requests.ValidatorDeposits[0].Amount++
	require.NotEqual(t, requests.ValidatorDeposits[0].Amount, msg.ExecutionRequests.ValidatorDeposits[0].Amount)

	wantRequestsRoot, err := msg.ExecutionRequests.HashTreeRoot()
	require.NoError(t, err)
	gotRequestsRoot, err := env.ExecutionRequestsRoot()
	require.NoError(t, err)
	require.Equal(t, wantRequestsRoot, gotRequestsRoot)
	require.Equal(t, 1, len(env.BuilderExits()))

	wantRoot, err := msg.HashTreeRoot()
	require.NoError(t, err)
	gotRoot, err := env.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, wantRoot, gotRoot)

	signature := bytes.Repeat([]byte{0xEE}, fieldparams.XMSSSignatureLength)
	signed, err := blocks.NewSignedExecutionPayloadEnvelope(env, signature)
	require.NoError(t, err)
	signedProto, ok := signed.Proto().(*ethpb.SignedExecutionPayloadEnvelopeIzar)
	require.Equal(t, true, ok)
	require.DeepEqual(t, signature, signed.XMSSSignature())
	require.Equal(t, [fieldparams.BLSSignatureLength]byte{}, signed.Signature())

	encoded, err := signed.MarshalSSZ()
	require.NoError(t, err)
	decoded := &ethpb.SignedExecutionPayloadEnvelopeIzar{}
	require.NoError(t, decoded.UnmarshalSSZ(encoded))
	require.Equal(t, true, proto.Equal(signedProto, decoded))

	blinded, err := signed.Blind()
	require.NoError(t, err)
	require.Equal(t, version.Izar, blinded.Envelope().Version())
	blindedRequestsRoot, err := blinded.Envelope().ExecutionRequestsRoot()
	require.NoError(t, err)
	require.Equal(t, wantRequestsRoot, blindedRequestsRoot)
	blindedBytes, err := blinded.MarshalSSZ()
	require.NoError(t, err)
	blindedProto := &ethpb.SignedBlindedExecutionPayloadEnvelopeIzar{}
	require.NoError(t, blindedProto.UnmarshalSSZ(blindedBytes))
	restored, err := blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(blindedProto)
	require.NoError(t, err)
	unblinded, err := restored.Unblind(msg.Payload)
	require.NoError(t, err)
	unblindedBytes, err := unblinded.MarshalSSZ()
	require.NoError(t, err)
	require.DeepEqual(t, encoded, unblindedBytes)
}

func TestExecutionPayloadEnvelope_SignatureLengthFollowsFork(t *testing.T) {
	blsSignature := bytes.Repeat([]byte{0xEE}, fieldparams.BLSSignatureLength)
	xmssSignature := bytes.Repeat([]byte{0xEE}, fieldparams.XMSSSignatureLength)

	_, err := blocks.WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeIzar{Message: validExecutionPayloadEnvelopeIzar(), Signature: blsSignature})
	require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
	_, err = blocks.WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeHeze{Message: validExecutionPayloadEnvelopeHeze(), Signature: xmssSignature})
	require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)

	heze, err := blocks.WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeHeze{Message: validExecutionPayloadEnvelopeHeze(), Signature: blsSignature})
	require.NoError(t, err)
	require.Equal(t, [fieldparams.BLSSignatureLength]byte(blsSignature), heze.Signature())
	require.Equal(t, 0, len(heze.XMSSSignature()))

	blinded := &ethpb.SignedBlindedExecutionPayloadEnvelopeIzar{
		Message: &ethpb.BlindedExecutionPayloadEnvelopeIzar{
			BlockHash:             bytes.Repeat([]byte{1}, 32),
			ExecutionRequests:     &enginev1.ExecutionRequestsIzar{},
			BeaconBlockRoot:       bytes.Repeat([]byte{2}, 32),
			ParentBlockHash:       bytes.Repeat([]byte{3}, 32),
			ParentBeaconBlockRoot: bytes.Repeat([]byte{4}, 32),
		},
		Signature: blsSignature,
	}
	_, err = blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(blinded)
	require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
	blinded.Signature = xmssSignature
	_, err = blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(blinded)
	require.NoError(t, err)
}
