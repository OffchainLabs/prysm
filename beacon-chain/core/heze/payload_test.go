package heze_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/heze"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestVerifyOmissionClaimsRoot(t *testing.T) {
	claims := []*enginev1.OmissionClaim{{TransactionHash: bytes.Repeat([]byte{0x0a}, 32), EvaluationIndex: 3}}
	env, err := blocks.WrappedROExecutionPayloadEnvelopeHeze(&ethpb.ExecutionPayloadEnvelopeHeze{
		Payload:               &enginev1.ExecutionPayloadGloas{},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
		BeaconBlockRoot:       make([]byte, 32),
		ParentBeaconBlockRoot: make([]byte, 32),
		OmissionClaims:        claims,
	})
	require.NoError(t, err)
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

	t.Run("matching root", func(t *testing.T) {
		require.NoError(t, heze.VerifyOmissionClaimsRoot(env, bidWithRoot(root[:])))
	})
	t.Run("mismatching root", func(t *testing.T) {
		require.ErrorContains(t, "omission claims root mismatch", heze.VerifyOmissionClaimsRoot(env, bidWithRoot(make([]byte, 32))))
	})
}
