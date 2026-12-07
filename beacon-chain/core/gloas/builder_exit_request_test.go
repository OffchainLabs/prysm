package gloas

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func activeBuilder(t *testing.T, execAddr []byte) (*ethpb.Builder, bls.SecretKey) {
	t.Helper()
	sk, err := bls.RandKey()
	require.NoError(t, err)
	return &ethpb.Builder{
		Pubkey:            sk.PublicKey().Marshal(),
		Version:           []byte{params.BeaconConfig().BuilderWithdrawalPrefixByte},
		ExecutionAddress:  execAddr,
		Balance:           100,
		WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
	}, sk
}

func TestProcessBuilderExitRequest_InitiatesExit(t *testing.T) {
	addr := bytes.Repeat([]byte{0x44}, 20)
	builder, _ := activeBuilder(t, addr)
	st := newGloasState(t, nil, []*ethpb.Builder{builder})

	req := &enginev1.BuilderExitRequest{SourceAddress: addr, Pubkey: builder.Pubkey}
	require.NoError(t, processBuilderExitRequest(st, req))

	idx, ok := st.BuilderIndexByPubkey(toBytes48(builder.Pubkey))
	require.Equal(t, true, ok)
	got, err := st.Builder(idx)
	require.NoError(t, err)
	require.Equal(t, params.BeaconConfig().MinBuilderWithdrawabilityDelay, got.WithdrawableEpoch)
}

func TestProcessBuilderExitRequest_UnknownPubkeyNoOp(t *testing.T) {
	st := newGloasState(t, nil, nil)
	req := &enginev1.BuilderExitRequest{SourceAddress: bytes.Repeat([]byte{0x44}, 20), Pubkey: make([]byte, 48)}
	require.NoError(t, processBuilderExitRequest(st, req))
}

func TestProcessBuilderExitRequest_WrongSourceAddressNoOp(t *testing.T) {
	addr := bytes.Repeat([]byte{0x44}, 20)
	builder, _ := activeBuilder(t, addr)
	st := newGloasState(t, nil, []*ethpb.Builder{builder})

	req := &enginev1.BuilderExitRequest{SourceAddress: bytes.Repeat([]byte{0x55}, 20), Pubkey: builder.Pubkey}
	require.NoError(t, processBuilderExitRequest(st, req))

	idx, _ := st.BuilderIndexByPubkey(toBytes48(builder.Pubkey))
	got, err := st.Builder(idx)
	require.NoError(t, err)
	require.Equal(t, params.BeaconConfig().FarFutureEpoch, got.WithdrawableEpoch)
}

func TestProcessBuilderExitRequestPQ(t *testing.T) {
	addr := bytes.Repeat([]byte{0x44}, 20)
	xmssPubkey := bytes.Repeat([]byte{0x77}, 32)

	newState := func(t *testing.T) state.BeaconState {
		st, err := state_native.New(&ethpb.BeaconStatePQ{
			DepositRequestsStartIndex: params.BeaconConfig().UnsetDepositRequestsStartIndex,
			Builders: []*ethpb.BuilderPQ{{
				Pubkey:            xmssPubkey,
				Version:           []byte{params.BeaconConfig().BuilderWithdrawalPrefixByte},
				ExecutionAddress:  addr,
				Balance:           100,
				WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
			}},
			FinalizedCheckpoint: &ethpb.Checkpoint{Epoch: 1, Root: make([]byte, 32)},
		})
		require.NoError(t, err)
		return st
	}
	withdrawableEpoch := func(t *testing.T, st state.BeaconState) primitives.Epoch {
		builder, err := st.Builder(0)
		require.NoError(t, err)
		return builder.WithdrawableEpoch
	}

	t.Run("zero prefix", func(t *testing.T) {
		st := newState(t)
		req := &enginev1.BuilderExitRequest{SourceAddress: addr, Pubkey: append(make([]byte, 16), xmssPubkey...)}
		require.NoError(t, processBuilderExitRequest(st, req))
		require.Equal(t, params.BeaconConfig().MinBuilderWithdrawabilityDelay, withdrawableEpoch(t, st))
	})

	t.Run("non-zero prefix is ignored", func(t *testing.T) {
		st := newState(t)
		req := &enginev1.BuilderExitRequest{SourceAddress: addr, Pubkey: append(bytes.Repeat([]byte{0xab}, 16), xmssPubkey...)}
		require.NoError(t, processBuilderExitRequest(st, req))
		require.Equal(t, params.BeaconConfig().MinBuilderWithdrawabilityDelay, withdrawableEpoch(t, st))
	})

	t.Run("unknown key", func(t *testing.T) {
		st := newState(t)
		req := &enginev1.BuilderExitRequest{SourceAddress: addr, Pubkey: append(make([]byte, 16), bytes.Repeat([]byte{0x78}, 32)...)}
		require.NoError(t, processBuilderExitRequest(st, req))
		require.Equal(t, params.BeaconConfig().FarFutureEpoch, withdrawableEpoch(t, st))
	})
}
