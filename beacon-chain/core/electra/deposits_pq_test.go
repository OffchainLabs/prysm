package electra_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func blsWithdrawalCredentialsPQ() []byte {
	cred := bytes.Repeat([]byte{0x11}, 32)
	cred[0] = params.BeaconConfig().BLSWithdrawalPrefixByte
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

func TestProcessPendingDepositsPQ_NewBLSWithdrawalCredentialsSkipped(t *testing.T) {
	tests := []struct {
		name   string
		pubkey []byte
	}{
		// A padded XMSS public key: its first 16 bytes are zero.
		{name: "XMSS deposit", pubkey: append(make([]byte, 16), bytes.Repeat([]byte{0xcc}, 32)...)},
		// A BLS public key: its first 16 bytes are not zero, so the deposit is a legacy deposit.
		{name: "legacy deposit", pubkey: bytes.Repeat([]byte{0xaa}, 48)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deposit := pendingDepositPQ(tt.pubkey, blsWithdrawalCredentialsPQ(), params.BeaconConfig().MinActivationBalance)
			st := newPQStateWithDeposits(t, nil, []*eth.PendingDeposit{deposit}, primitives.Gwei(deposit.Amount))

			require.NoError(t, electra.ProcessPendingDeposits(t.Context(), st, 0))

			require.Equal(t, 0, st.NumValidators())
			pending, err := st.PendingDeposits()
			require.NoError(t, err)
			require.Equal(t, 0, len(pending))
		})
	}
}

func TestProcessPendingDepositsPQ_BLSWithdrawalCredentialsTopUp(t *testing.T) {
	pubkey := bytes.Repeat([]byte{0xcc}, 32)
	validator := &eth.ValidatorPQ{
		PublicKey:                  pubkey,
		VrfRoot:                    make([]byte, 32),
		WithdrawalCredentials:      blsWithdrawalCredentialsPQ(),
		EffectiveBalance:           params.BeaconConfig().MinActivationBalance,
		ActivationEligibilityEpoch: 0,
		ActivationEpoch:            0,
		ExitEpoch:                  params.BeaconConfig().FarFutureEpoch,
		WithdrawableEpoch:          params.BeaconConfig().FarFutureEpoch,
	}
	deposit := pendingDepositPQ(append(make([]byte, 16), pubkey...), blsWithdrawalCredentialsPQ(), params.BeaconConfig().EffectiveBalanceIncrement)
	st := newPQStateWithDeposits(t, []*eth.ValidatorPQ{validator}, []*eth.PendingDeposit{deposit}, primitives.Gwei(deposit.Amount))

	require.NoError(t, electra.ProcessPendingDeposits(t.Context(), st, 0))

	balance, err := st.BalanceAtIndex(0)
	require.NoError(t, err)
	require.Equal(t, validator.EffectiveBalance+deposit.Amount, balance)
	pending, err := st.PendingDeposits()
	require.NoError(t, err)
	require.Equal(t, 0, len(pending))
}
