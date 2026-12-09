package gloas

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// A BLS public key: its first 16 bytes are not zero, so a deposit for it is a legacy deposit.
var legacyBuilderPubkeyPQ = bytes.Repeat([]byte{0xbb}, 48)

func newPQStateWithBuilders(t *testing.T, builders []*ethpb.BuilderPQ) state.BeaconState {
	t.Helper()
	st, err := state_native.New(&ethpb.BeaconStatePQ{
		Builders:            builders,
		FinalizedCheckpoint: &ethpb.Checkpoint{Epoch: 1, Root: make([]byte, 32)},
	})
	require.NoError(t, err)
	return st
}

func TestProcessBuilderDepositRequestsPQ_LegacyDepositDoesNotTopUpBuilderWithOtherAddress(t *testing.T) {
	derived := helpers.DepositPubkeyPQ(legacyBuilderPubkeyPQ)
	amount := params.BeaconConfig().MinDepositAmount
	// A regular deposit for the XMSS key derived from the BLS key, with another execution address, comes first.
	regular := &enginev1.BuilderDepositRequest{
		Pubkey:                derived[:],
		WithdrawalCredentials: builderWithdrawalCredentialsAt(0x77),
		Amount:                amount,
		Signature:             make([]byte, 96),
	}
	legacy := &enginev1.BuilderDepositRequest{
		Pubkey:                legacyBuilderPubkeyPQ,
		WithdrawalCredentials: builderWithdrawalCredentialsAt(0x22),
		Amount:                amount,
		Signature:             make([]byte, 96),
	}
	st := newPQStateWithBuilders(t, nil)

	require.NoError(t, ProcessBuilderDepositRequests(t.Context(), st, []*enginev1.BuilderDepositRequest{regular, legacy}))

	builders, err := st.Builders()
	require.NoError(t, err)
	require.Equal(t, 1, len(builders))
	idx, ok := st.BuilderIndexByPubkey(derived)
	require.Equal(t, true, ok)
	builder, err := st.Builder(idx)
	require.NoError(t, err)
	require.DeepEqual(t, regular.WithdrawalCredentials[12:], builder.ExecutionAddress)
	require.Equal(t, amount, uint64(builder.Balance))
	require.Equal(t, params.BeaconConfig().FarFutureEpoch, builder.WithdrawableEpoch)
}

func TestProcessBuilderDepositRequestsPQ_LegacyDepositTopsUpBuilderWithSameAddress(t *testing.T) {
	derived := helpers.DepositPubkeyPQ(legacyBuilderPubkeyPQ)
	cred := builderWithdrawalCredentialsAt(0x22)
	st := newPQStateWithBuilders(t, []*ethpb.BuilderPQ{{
		Pubkey:            derived[16:],
		Version:           []byte{params.BeaconConfig().PayloadBuilderVersion},
		ExecutionAddress:  cred[12:],
		Balance:           1000,
		WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
	}})
	legacy := &enginev1.BuilderDepositRequest{
		Pubkey:                legacyBuilderPubkeyPQ,
		WithdrawalCredentials: cred,
		Amount:                234,
		Signature:             make([]byte, 96),
	}

	require.NoError(t, ProcessBuilderDepositRequests(t.Context(), st, []*enginev1.BuilderDepositRequest{legacy}))

	builders, err := st.Builders()
	require.NoError(t, err)
	require.Equal(t, 1, len(builders))
	builder, err := st.Builder(0)
	require.NoError(t, err)
	require.Equal(t, uint64(1234), uint64(builder.Balance))
}
