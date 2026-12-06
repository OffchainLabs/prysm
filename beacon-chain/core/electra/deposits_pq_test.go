package electra_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// A BLS public key: its first 16 bytes are not zero, so a deposit for it is a legacy deposit.
var legacyDepositPubkeyPQ = bytes.Repeat([]byte{0xaa}, 48)

func withdrawalCredentialsPQ(b byte) []byte {
	cred := make([]byte, 32)
	cred[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
	copy(cred[12:], bytes.Repeat([]byte{b}, 20))
	return cred
}

func pendingDepositPQ(pubkey, cred []byte, amount uint64) *eth.PendingDeposit {
	return &eth.PendingDeposit{
		PublicKey:             pubkey,
		WithdrawalCredentials: cred,
		Amount:                amount,
		Signature:             make([]byte, 96),
	}
}

func newPQStateWithDeposits(t *testing.T, validators []*eth.ValidatorPQ, deposits []*eth.PendingDeposit, balanceToConsume primitives.Gwei) state.BeaconState {
	t.Helper()
	balances := make([]uint64, len(validators))
	for i, v := range validators {
		balances[i] = v.EffectiveBalance
	}
	st, err := state_native.New(&eth.BeaconStatePQ{
		Validators:                 validators,
		Balances:                   balances,
		InactivityScores:           make([]uint64, len(validators)),
		PreviousEpochParticipation: make([]byte, len(validators)),
		CurrentEpochParticipation:  make([]byte, len(validators)),
		PendingDeposits:            deposits,
		DepositBalanceToConsume:    balanceToConsume,
		FinalizedCheckpoint:        &eth.Checkpoint{Epoch: 1, Root: make([]byte, 32)},
	})
	require.NoError(t, err)
	return st
}

func TestProcessPendingDepositsPQ_LegacyDepositDoesNotTopUpValidatorWithOtherCredentials(t *testing.T) {
	derived := helpers.DepositPubkeyPQ(legacyDepositPubkeyPQ)
	// A regular deposit for the XMSS key derived from the BLS key, with other credentials, comes first.
	regular := pendingDepositPQ(derived[:], withdrawalCredentialsPQ(0x77), params.BeaconConfig().EffectiveBalanceIncrement)
	legacy := pendingDepositPQ(legacyDepositPubkeyPQ, withdrawalCredentialsPQ(0x11), params.BeaconConfig().MinActivationBalance)
	st := newPQStateWithDeposits(t, nil, []*eth.PendingDeposit{regular, legacy}, primitives.Gwei(regular.Amount+legacy.Amount))

	require.NoError(t, electra.ProcessPendingDeposits(t.Context(), st, 0))

	require.Equal(t, 1, st.NumValidators())
	index, ok := st.ValidatorIndexByPubkey(derived)
	require.Equal(t, true, ok)
	val, err := st.ValidatorAtIndexReadOnly(index)
	require.NoError(t, err)
	require.DeepEqual(t, regular.WithdrawalCredentials, val.GetWithdrawalCredentials())
	balance, err := st.BalanceAtIndex(index)
	require.NoError(t, err)
	require.Equal(t, regular.Amount, balance)
	pending, err := st.PendingDeposits()
	require.NoError(t, err)
	require.Equal(t, 0, len(pending))
}

func TestProcessPendingDepositsPQ_LegacyDepositTopsUpWithdrawnValidatorWithSameCredentials(t *testing.T) {
	derived := helpers.DepositPubkeyPQ(legacyDepositPubkeyPQ)
	deposit := pendingDepositPQ(legacyDepositPubkeyPQ, withdrawalCredentialsPQ(0x11), params.BeaconConfig().EffectiveBalanceIncrement)
	validator := &eth.ValidatorPQ{
		PublicKey:             derived[16:],
		VrfRoot:               make([]byte, 32),
		WithdrawalCredentials: deposit.WithdrawalCredentials,
		EffectiveBalance:      params.BeaconConfig().MinActivationBalance,
		ExitEpoch:             0,
		WithdrawableEpoch:     0,
	}
	st := newPQStateWithDeposits(t, []*eth.ValidatorPQ{validator}, []*eth.PendingDeposit{deposit}, 0)

	require.NoError(t, electra.ProcessPendingDeposits(t.Context(), st, 0))

	balance, err := st.BalanceAtIndex(0)
	require.NoError(t, err)
	require.Equal(t, validator.EffectiveBalance+deposit.Amount, balance)
	pending, err := st.PendingDeposits()
	require.NoError(t, err)
	require.Equal(t, 0, len(pending))
}

func TestProcessPendingDepositsPQ_LegacyDepositConsumesChurn(t *testing.T) {
	churn := helpers.ActivationChurnLimitForVersion(newPQStateWithDeposits(t, nil, nil, 0).Version(), 0)
	deposit := pendingDepositPQ(legacyDepositPubkeyPQ, withdrawalCredentialsPQ(0x11), uint64(churn)+1)
	st := newPQStateWithDeposits(t, nil, []*eth.PendingDeposit{deposit}, 0)

	require.NoError(t, electra.ProcessPendingDeposits(t.Context(), st, 0))

	require.Equal(t, 0, st.NumValidators())
	pending, err := st.PendingDeposits()
	require.NoError(t, err)
	require.Equal(t, 1, len(pending))
	consume, err := st.DepositBalanceToConsume()
	require.NoError(t, err)
	require.Equal(t, churn, consume)
}
