package verification

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestVerifyOmissionClaimsRoot(t *testing.T) {
	claims := []*enginev1.OmissionClaim{{TransactionHash: bytes.Repeat([]byte{0x0b}, 32), EvaluationIndex: 1}}
	root, err := blocks.OmissionClaimsRoot(claims)
	require.NoError(t, err)
	bidWithRoot := func(r []byte) interfaces.ROExecutionPayloadBid {
		bid, err := blocks.WrappedROExecutionPayloadBidHeze(&ethpb.ExecutionPayloadBidHeze{
			ParentBlockHash:       make([]byte, 32),
			ParentBlockRoot:       make([]byte, 32),
			BlockHash:             make([]byte, 32),
			PrevRandao:            make([]byte, 32),
			FeeRecipient:          make([]byte, 20),
			ExecutionRequestsRoot: make([]byte, 32),
			InclusionListBits:     make([]byte, 2),
			OmissionClaimsRoot:    r,
		})
		require.NoError(t, err)
		return bid
	}
	hezeEnvelope, err := blocks.WrappedROSignedExecutionPayloadEnvelopeHeze(&ethpb.SignedExecutionPayloadEnvelopeHeze{
		Message: &ethpb.ExecutionPayloadEnvelopeHeze{
			Payload:               &enginev1.ExecutionPayloadGloas{},
			ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
			BeaconBlockRoot:       make([]byte, 32),
			ParentBeaconBlockRoot: make([]byte, 32),
			OmissionClaims:        claims,
		},
		Signature: make([]byte, 96),
	})
	require.NoError(t, err)

	t.Run("heze envelope with the bid root", func(t *testing.T) {
		v := NewEnvelopeVerifier(hezeEnvelope, GossipExecutionPayloadEnvelopeRequirements)
		require.NoError(t, v.VerifyOmissionClaimsRoot(bidWithRoot(root[:])))
	})
	t.Run("heze envelope with another bid root", func(t *testing.T) {
		v := NewEnvelopeVerifier(hezeEnvelope, GossipExecutionPayloadEnvelopeRequirements)
		require.ErrorIs(t, v.VerifyOmissionClaimsRoot(bidWithRoot(make([]byte, 32))), ErrIncorrectOmissionClaimsRoot)
	})
}
