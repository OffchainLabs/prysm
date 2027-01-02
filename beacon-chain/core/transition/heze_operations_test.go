package transition_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestVerifyOperationLengths_Heze(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	require.IsNil(t, st.Eth1Data())

	t.Run("empty body", func(t *testing.T) {
		signed, err := blocks.NewSignedBeaconBlock(util.NewBeaconBlockHeze())
		require.NoError(t, err)
		_, err = transition.VerifyOperationLengths(t.Context(), st, signed.Block())
		require.NoError(t, err)
	})

	t.Run("too many voluntary exits", func(t *testing.T) {
		blk := util.NewBeaconBlockHeze()
		n := params.BeaconConfig().MaxVoluntaryExits + 1
		blk.Block.Body.VoluntaryExits = make([]*ethpb.SignedVoluntaryExit, n)
		for i := range blk.Block.Body.VoluntaryExits {
			blk.Block.Body.VoluntaryExits[i] = &ethpb.SignedVoluntaryExit{Exit: &ethpb.VoluntaryExit{}, Signature: make([]byte, 96)}
		}
		signed, err := blocks.NewSignedBeaconBlock(blk)
		require.NoError(t, err)
		_, err = transition.VerifyOperationLengths(t.Context(), st, signed.Block())
		require.ErrorContains(t, "number of voluntary exits", err)
	})
}

func TestApplyParentExecutionPayload_ByFork(t *testing.T) {
	registration := &enginev1.BuilderPQRegistrationRequest{
		SourceAddress: bytes.Repeat([]byte{1}, 20),
		BuilderPubkey: bytes.Repeat([]byte{2}, 48),
		PqData:        bytes.Repeat([]byte{3}, 40),
	}
	gloasRequests := &enginev1.ExecutionRequestsGloas{}
	hezeRequests := &enginev1.ExecutionRequestsHeze{BuilderPqRegistrations: []*enginev1.BuilderPQRegistrationRequest{registration}}
	tooMany := &enginev1.ExecutionRequestsHeze{
		BuilderPqRegistrations: make([]*enginev1.BuilderPQRegistrationRequest, params.BeaconConfig().MaxBuilderPQRegistrationRequestsPerPayload+1),
	}

	gloasState, err := util.NewBeaconStateGloas()
	require.NoError(t, err)
	require.NoError(t, transition.ApplyParentExecutionPayload(t.Context(), gloasState, gloasRequests))
	require.ErrorContains(t, "cannot be applied to a gloas state", transition.ApplyParentExecutionPayload(t.Context(), gloasState, hezeRequests))
	require.ErrorContains(t, "nil execution requests", transition.ApplyParentExecutionPayload(t.Context(), gloasState, (*enginev1.ExecutionRequestsGloas)(nil)))

	hezeState, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	require.NoError(t, hezeState.SetBuilders([]*ethpb.Builder{{
		Pubkey:            registration.BuilderPubkey,
		Version:           []byte{0},
		ExecutionAddress:  registration.SourceAddress,
		WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
	}}))
	require.NoError(t, transition.ApplyParentExecutionPayload(t.Context(), hezeState, gloasRequests))
	registered, err := hezeState.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 0, len(registered))
	require.NoError(t, transition.ApplyParentExecutionPayload(t.Context(), hezeState, hezeRequests))
	registered, err = hezeState.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 1, len(registered))
	require.DeepEqual(t, registration.PqData, registered[0].PqData)
	require.ErrorContains(t, "too many builder pq registration requests", transition.ApplyParentExecutionPayload(t.Context(), hezeState, tooMany))
	require.ErrorContains(t, "unsupported execution requests type", transition.ApplyParentExecutionPayload(t.Context(), hezeState, nil))
}
