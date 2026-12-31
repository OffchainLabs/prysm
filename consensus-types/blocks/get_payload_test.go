package blocks_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestNewGetPayloadResponse_ExecutionRequestsByFork(t *testing.T) {
	heze := &enginev1.ExecutionRequestsHeze{
		Deposits: []*enginev1.DepositRequest{{Pubkey: make([]byte, 48), WithdrawalCredentials: make([]byte, 32), Amount: 1, Signature: make([]byte, 96)}},
		BuilderPqRegistrations: []*enginev1.BuilderPQRegistrationRequest{{
			SourceAddress: make([]byte, 20), BuilderPubkey: make([]byte, 48), PqData: make([]byte, 40),
		}},
	}
	encoded, err := enginev1.EncodeExecutionRequestsHeze(heze)
	require.NoError(t, err)
	raw := make([][]byte, len(encoded))
	for i := range encoded {
		raw[i] = encoded[i]
	}
	payload := validExecutionPayloadEnvelope().Payload

	t.Run("heze", func(t *testing.T) {
		resp, err := blocks.NewGetPayloadResponse(&enginev1.ExecutionBundleHeze{Payload: payload, ExecutionRequests: raw})
		require.NoError(t, err)
		require.Equal(t, true, resp.ExecutionRequestsGloas == nil)
		require.Equal(t, 1, len(resp.ExecutionRequestsHeze.BuilderPqRegistrations))
		want, err := heze.HashTreeRoot()
		require.NoError(t, err)
		got, err := resp.ExecutionRequestsRoot()
		require.NoError(t, err)
		require.Equal(t, want, got)
	})

	t.Run("gloas", func(t *testing.T) {
		resp, err := blocks.NewGetPayloadResponse(&enginev1.ExecutionBundleGloas{Payload: payload, ExecutionRequests: raw[:1]})
		require.NoError(t, err)
		require.Equal(t, true, resp.ExecutionRequestsHeze == nil)
		want, err := heze.Gloas().HashTreeRoot()
		require.NoError(t, err)
		got, err := resp.ExecutionRequestsRoot()
		require.NoError(t, err)
		require.Equal(t, want, got)
	})

	t.Run("no requests", func(t *testing.T) {
		_, err := (&blocks.GetPayloadResponse{}).ExecutionRequestsRoot()
		require.ErrorContains(t, "payload response has no execution requests", err)
	})

	t.Run("gloas bundle with a heze request type", func(t *testing.T) {
		_, err := blocks.NewGetPayloadResponse(&enginev1.ExecutionBundleGloas{Payload: payload, ExecutionRequests: raw})
		require.ErrorContains(t, "unsupported request type 6", err)
	})
}
