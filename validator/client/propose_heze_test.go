package client

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"go.uber.org/mock/gomock"
)

func TestSignExecutionPayloadEnvelopeHeze(t *testing.T) {
	validator, m, _, finish := setup(t, false)
	defer finish()

	kp := testKeyFromBytes(t, []byte{1})
	validator.km = newMockKeymanager(t, kp)

	builderDomain := make([]byte, 32)
	copy(builderDomain, params.BeaconConfig().DomainBeaconBuilder[:])
	m.validatorClient.EXPECT().
		DomainData(gomock.Any(), gomock.Any()).
		Return(&ethpb.DomainResponse{SignatureDomain: builderDomain}, nil)

	claims := []*enginev1.OmissionClaim{{TransactionHash: bytes.Repeat([]byte{0x0c}, 32), EvaluationIndex: 1}}
	envelope := consensusblocks.ExecutionPayloadEnvelopeHezeFromGloas(testExecutionPayloadEnvelope(100, 42), claims)

	signed, err := validator.signExecutionPayloadEnvelopeHeze(t.Context(), kp.pub, 100, envelope)
	require.NoError(t, err)
	require.Equal(t, envelope, signed.Message)

	// The signature covers the Heze envelope, so it covers the omission claims.
	signingRoot, err := signing.ComputeSigningRoot(envelope, builderDomain)
	require.NoError(t, err)
	gloasRoot, err := signing.ComputeSigningRoot(testExecutionPayloadEnvelope(100, 42), builderDomain)
	require.NoError(t, err)
	require.NotEqual(t, gloasRoot, signingRoot)
	sig, err := bls.SignatureFromBytes(signed.Signature)
	require.NoError(t, err)
	require.Equal(t, true, sig.Verify(kp.pri.PublicKey(), signingRoot[:]))
}
