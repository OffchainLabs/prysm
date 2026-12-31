package electra_test

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	stateTesting "github.com/OffchainLabs/prysm/v7/beacon-chain/state/testing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestProcessPendingDepositsMultiplesSameDeposits(t *testing.T) {
	const (
		depositCount      = uint64(2)
		amountETH         = uint64(32)
		slot              = 0
		activeBalanceGwei = 10_000
	)

	state := stateWithActiveBalanceETH(t, 0)

	secretKey, err := bls.RandKey()
	require.NoError(t, err)

	withdrawalCredentialsBytes := make([]byte, 32)
	withdrawalCredentialsBytes[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
	withdrawalCredentials := bytesutil.ToBytes32(withdrawalCredentialsBytes)

	validators := state.Validators()
	require.Equal(t, 0, len(validators))

	deposits := make([]*eth.PendingDeposit, 0, depositCount)
	for range depositCount {
		deposit := stateTesting.GeneratePendingDeposit(t, secretKey, amountETH, withdrawalCredentials, slot)
		deposits = append(deposits, deposit)
	}

	err = state.SetPendingDeposits(deposits)
	require.NoError(t, err)

	err = electra.ProcessPendingDeposits(t.Context(), state, activeBalanceGwei)
	require.NoError(t, err)

	// The first deposit should create a new validator,
	// and the second deposit should top up the same validator
	// We should have 1 validator with balance of 64 ETH.
	validators = state.Validators()
	require.Equal(t, 1, len(validators))

	balance, err := state.BalanceAtIndex(0)
	require.NoError(t, err)
	require.Equal(t, depositCount*amountETH, balance)
}

func TestProcessPendingDeposits(t *testing.T) {
	tests := []struct {
		name    string
		state   state.BeaconState
		wantErr bool
		check   func(*testing.T, state.BeaconState)
	}{
		{
			name:    "nil state fails",
			state:   nil,
			wantErr: true,
		},
		{
			name: "no deposits resets balance to consume",
			state: func() state.BeaconState {
				st := stateWithActiveBalanceETH(t, 1_000)
				require.NoError(t, st.SetDepositBalanceToConsume(100))
				return st
			}(),
			check: func(t *testing.T, st state.BeaconState) {
				res, err := st.DepositBalanceToConsume()
				require.NoError(t, err)
				require.Equal(t, primitives.Gwei(0), res)
			},
		},
		{
			name: "more deposits than balance to consume processes partial deposits",
			state: func() state.BeaconState {
				amountAvailForProcessing := helpers.ActivationExitChurnLimit(1_000 * 1e9)
				depositAmount := uint64(amountAvailForProcessing) / 10
				st := stateWithPendingDeposits(t, 1_000, 20, depositAmount)
				require.NoError(t, st.SetDepositBalanceToConsume(100))
				return st
			}(),
			check: func(t *testing.T, st state.BeaconState) {
				amountAvailForProcessing := helpers.ActivationExitChurnLimit(1_000 * 1e9)
				res, err := st.DepositBalanceToConsume()
				require.NoError(t, err)
				require.Equal(t, primitives.Gwei(100), res)
				// Validators 0..9 should have their balance increased
				for i := range primitives.ValidatorIndex(10) {
					b, err := st.BalanceAtIndex(i)
					require.NoError(t, err)
					require.Equal(t, params.BeaconConfig().MinActivationBalance+uint64(amountAvailForProcessing)/10, b)
				}

				// Half of the balance deposits should have been processed.
				remaining, err := st.PendingDeposits()
				require.NoError(t, err)
				require.Equal(t, 10, len(remaining))
			},
		},
		{
			name: "withdrawn validators should not consume churn",
			state: func() state.BeaconState {
				amountAvailForProcessing := helpers.ActivationExitChurnLimit(1_000 * 1e9)
				depositAmount := uint64(amountAvailForProcessing)
				// set the pending deposits to the maximum churn limit
				st := stateWithPendingDeposits(t, 1_000, 2, depositAmount)
				vals := st.Validators()
				vals[1].WithdrawableEpoch = 0
				require.NoError(t, st.SetValidators(vals))
				return st
			}(),
			check: func(t *testing.T, st state.BeaconState) {
				amountAvailForProcessing := helpers.ActivationExitChurnLimit(1_000 * 1e9)
				// Validators 0..9 should have their balance increased
				for i := range primitives.ValidatorIndex(2) {
					b, err := st.BalanceAtIndex(i)
					require.NoError(t, err)
					require.Equal(t, params.BeaconConfig().MinActivationBalance+uint64(amountAvailForProcessing), b)
				}

				// All pending deposits should have been processed
				remaining, err := st.PendingDeposits()
				require.NoError(t, err)
				require.Equal(t, 0, len(remaining))
			},
		},
		{
			name: "less deposits than balance to consume processes all deposits",
			state: func() state.BeaconState {
				amountAvailForProcessing := helpers.ActivationExitChurnLimit(1_000 * 1e9)
				depositAmount := uint64(amountAvailForProcessing) / 5
				st := stateWithPendingDeposits(t, 1_000, 5, depositAmount)
				require.NoError(t, st.SetDepositBalanceToConsume(0))
				return st
			}(),
			check: func(t *testing.T, st state.BeaconState) {
				amountAvailForProcessing := helpers.ActivationExitChurnLimit(1_000 * 1e9)
				res, err := st.DepositBalanceToConsume()
				require.NoError(t, err)
				require.Equal(t, primitives.Gwei(0), res)
				// Validators 0..4 should have their balance increased
				for i := range primitives.ValidatorIndex(4) {
					b, err := st.BalanceAtIndex(i)
					require.NoError(t, err)
					require.Equal(t, params.BeaconConfig().MinActivationBalance+uint64(amountAvailForProcessing)/5, b)
				}

				// All of the balance deposits should have been processed.
				remaining, err := st.PendingDeposits()
				require.NoError(t, err)
				require.Equal(t, 0, len(remaining))
			},
		},
		{
			name: "process pending deposit for unknown key, activates new key",
			state: func() state.BeaconState {
				st := stateWithActiveBalanceETH(t, 0)
				sk, err := bls.RandKey()
				require.NoError(t, err)
				wc := make([]byte, 32)
				wc[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
				wc[31] = byte(0)
				dep := stateTesting.GeneratePendingDeposit(t, sk, params.BeaconConfig().MinActivationBalance, bytesutil.ToBytes32(wc), 0)
				require.NoError(t, st.SetPendingDeposits([]*eth.PendingDeposit{dep}))
				require.Equal(t, 0, len(st.Validators()))
				require.Equal(t, 0, len(st.Balances()))
				return st
			}(),
			check: func(t *testing.T, st state.BeaconState) {
				res, err := st.DepositBalanceToConsume()
				require.NoError(t, err)
				require.Equal(t, primitives.Gwei(0), res)
				b, err := st.BalanceAtIndex(0)
				require.NoError(t, err)
				require.Equal(t, params.BeaconConfig().MinActivationBalance, b)

				// All of the balance deposits should have been processed.
				remaining, err := st.PendingDeposits()
				require.NoError(t, err)
				require.Equal(t, 0, len(remaining))

				// validator becomes active
				require.Equal(t, 1, len(st.Validators()))
				require.Equal(t, 1, len(st.Balances()))
			},
		},
		{
			name: "process excess balance as a topup",
			state: func() state.BeaconState {
				excessBalance := uint64(100)
				st := stateWithActiveBalanceETH(t, 32)
				validators := st.Validators()
				sk, err := bls.RandKey()
				require.NoError(t, err)
				wc := make([]byte, 32)
				wc[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
				wc[31] = byte(0)
				validators[0].PublicKey = sk.PublicKey().Marshal()
				validators[0].WithdrawalCredentials = wc
				dep := stateTesting.GeneratePendingDeposit(t, sk, excessBalance, bytesutil.ToBytes32(wc), 0)
				require.NoError(t, st.SetValidators(validators))
				require.NoError(t, st.SetPendingDeposits([]*eth.PendingDeposit{dep}))
				return st
			}(),
			check: func(t *testing.T, st state.BeaconState) {
				res, err := st.DepositBalanceToConsume()
				require.NoError(t, err)
				require.Equal(t, primitives.Gwei(0), res)
				b, err := st.BalanceAtIndex(0)
				require.NoError(t, err)
				require.Equal(t, params.BeaconConfig().MinActivationBalance+uint64(100), b)

				// All of the balance deposits should have been processed.
				remaining, err := st.PendingDeposits()
				require.NoError(t, err)
				require.Equal(t, 0, len(remaining))
			},
		},
		{
			name: "exiting validator deposit postponed",
			state: func() state.BeaconState {
				amountAvailForProcessing := helpers.ActivationExitChurnLimit(1_000 * 1e9)
				depositAmount := uint64(amountAvailForProcessing) / 5
				st := stateWithPendingDeposits(t, 1_000, 5, depositAmount)
				require.NoError(t, st.SetDepositBalanceToConsume(0))
				v, err := st.ValidatorAtIndex(0)
				require.NoError(t, err)
				v.ExitEpoch = 10
				v.WithdrawableEpoch = 20
				require.NoError(t, st.UpdateValidatorAtIndex(0, v))
				return st
			}(),
			check: func(t *testing.T, st state.BeaconState) {
				amountAvailForProcessing := helpers.ActivationExitChurnLimit(1_000 * 1e9)
				res, err := st.DepositBalanceToConsume()
				require.NoError(t, err)
				require.Equal(t, primitives.Gwei(0), res)
				// Validators 1..4 should have their balance increased
				for i := primitives.ValidatorIndex(1); i < 4; i++ {
					b, err := st.BalanceAtIndex(i)
					require.NoError(t, err)
					require.Equal(t, params.BeaconConfig().MinActivationBalance+uint64(amountAvailForProcessing)/5, b)
				}

				// All of the balance deposits should have been processed, except validator index 0 was
				// added back to the pending deposits queue.
				remaining, err := st.PendingDeposits()
				require.NoError(t, err)
				require.Equal(t, 1, len(remaining))
			},
		},
		{
			name: "exited validator balance increased",
			state: func() state.BeaconState {
				st := stateWithPendingDeposits(t, 1_000, 1, 1_000_000)
				v, err := st.ValidatorAtIndex(0)
				require.NoError(t, err)
				v.ExitEpoch = 2
				v.WithdrawableEpoch = 8
				require.NoError(t, st.UpdateValidatorAtIndex(0, v))
				require.NoError(t, st.UpdateBalancesAtIndex(0, 100_000))
				return st
			}(),
			check: func(t *testing.T, st state.BeaconState) {
				res, err := st.DepositBalanceToConsume()
				require.NoError(t, err)
				require.Equal(t, primitives.Gwei(0), res)
				b, err := st.BalanceAtIndex(0)
				require.NoError(t, err)
				require.Equal(t, uint64(1_100_000), b)

				// All of the balance deposits should have been processed.
				remaining, err := st.PendingDeposits()
				require.NoError(t, err)
				require.Equal(t, 0, len(remaining))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tab uint64
			var err error
			if tt.state != nil {
				// The caller of this method would normally have the precompute balance values for total
				// active balance for this epoch. For ease of test setup, we will compute total active
				// balance from the given state.
				tab, err = helpers.TotalActiveBalance(t.Context(), tt.state)
			}
			require.NoError(t, err)
			err = electra.ProcessPendingDeposits(context.TODO(), tt.state, primitives.Gwei(tab))
			require.Equal(t, tt.wantErr, err != nil, "wantErr=%v, got err=%s", tt.wantErr, err)
			if tt.check != nil {
				tt.check(t, tt.state)
			}
		})
	}
}

func TestProcessPendingDeposits_Eth1BridgeGate(t *testing.T) {
	// Queue a deposit request while the Eth1 bridge is unfinished, i.e. `eth1_deposit_index` has
	// not caught up with `deposit_requests_start_index`.
	withUnfinishedBridge := func(t *testing.T, st state.BeaconState, startIndex uint64) uint64 {
		require.NoError(t, st.SetSlot(10*params.BeaconConfig().SlotsPerEpoch))
		require.NoError(t, st.SetFinalizedCheckpoint(&eth.Checkpoint{Epoch: 1, Root: make([]byte, 32)}))
		require.NoError(t, st.SetEth1DepositIndex(0))
		require.NoError(t, st.SetDepositRequestsStartIndex(startIndex))
		val, err := st.ValidatorAtIndex(0)
		require.NoError(t, err)
		require.NoError(t, st.SetPendingDeposits([]*eth.PendingDeposit{{
			PublicKey:             val.PublicKey,
			WithdrawalCredentials: val.WithdrawalCredentials,
			Amount:                1_000,
			Signature:             make([]byte, fieldparams.BLSSignatureLength),
			Slot:                  1,
		}}))
		bal, err := st.BalanceAtIndex(0)
		require.NoError(t, err)
		return bal
	}

	unset := params.BeaconConfig().UnsetDepositRequestsStartIndex

	for _, tt := range []struct {
		name       string
		newState   func(testing.TB) state.BeaconState
		startIndex uint64
		applied    bool
	}{
		{
			name:       "electra postpones deposit requests until Eth1 bridge deposits are applied",
			newState:   func(t testing.TB) state.BeaconState { st, _ := util.DeterministicGenesisStateElectra(t, 64); return st },
			startIndex: unset,
		},
		{
			name:       "electra postpones deposit requests mid-bridge",
			newState:   func(t testing.TB) state.BeaconState { st, _ := util.DeterministicGenesisStateElectra(t, 64); return st },
			startIndex: 5,
		},
		{
			name:       "fulu processes deposit requests without the Eth1 bridge gate",
			newState:   func(t testing.TB) state.BeaconState { st, _ := util.DeterministicGenesisStateFulu(t, 64); return st },
			startIndex: unset,
			applied:    true,
		},
		{
			name:       "fulu processes deposit requests mid-bridge",
			newState:   func(t testing.TB) state.BeaconState { st, _ := util.DeterministicGenesisStateFulu(t, 64); return st },
			startIndex: 5,
			applied:    true,
		},
		{
			name:       "gloas processes deposit requests without the Eth1 bridge gate",
			newState:   func(t testing.TB) state.BeaconState { st, _ := util.DeterministicGenesisStateGloas(t, 64); return st },
			startIndex: unset,
			applied:    true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st := tt.newState(t)
			balBefore := withUnfinishedBridge(t, st, tt.startIndex)

			require.NoError(t, electra.ProcessPendingDeposits(t.Context(), st, 10_000))

			wantBal, wantRemaining := balBefore, 1
			if tt.applied {
				wantBal, wantRemaining = balBefore+1_000, 0
			}
			balAfter, err := st.BalanceAtIndex(0)
			require.NoError(t, err)
			require.Equal(t, wantBal, balAfter)
			remaining, err := st.PendingDeposits()
			require.NoError(t, err)
			require.Equal(t, wantRemaining, len(remaining))
		})
	}
}

func TestBatchProcessNewPendingDeposits(t *testing.T) {
	t.Run("one valid deposit one garbage deposit", func(t *testing.T) {
		st := stateWithActiveBalanceETH(t, 0)
		require.Equal(t, 0, len(st.Validators()))
		require.Equal(t, 0, len(st.Balances()))
		sk, err := bls.RandKey()
		require.NoError(t, err)
		wc := make([]byte, 32)
		wc[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
		wc[31] = byte(0)
		validDep := stateTesting.GeneratePendingDeposit(t, sk, params.BeaconConfig().MinActivationBalance, bytesutil.ToBytes32(wc), 0)
		invalidDep := &eth.PendingDeposit{PublicKey: make([]byte, 48)}
		deps := []*eth.PendingDeposit{validDep, invalidDep}
		require.NoError(t, electra.BatchProcessNewPendingDeposits(t.Context(), st, deps))
		require.Equal(t, 1, len(st.Validators()))
		require.Equal(t, 1, len(st.Balances()))
	})

	t.Run("two valid deposits from same key", func(t *testing.T) {
		st := stateWithActiveBalanceETH(t, 0)
		require.Equal(t, 0, len(st.Validators()))
		require.Equal(t, 0, len(st.Balances()))
		sk, err := bls.RandKey()
		require.NoError(t, err)
		wc := make([]byte, 32)
		wc[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
		wc[31] = byte(0)
		validDep := stateTesting.GeneratePendingDeposit(t, sk, params.BeaconConfig().MinActivationBalance, bytesutil.ToBytes32(wc), 0)
		deps := []*eth.PendingDeposit{validDep, validDep}
		require.NoError(t, electra.BatchProcessNewPendingDeposits(t.Context(), st, deps))
		require.Equal(t, 1, len(st.Validators()))
		require.Equal(t, 1, len(st.Balances()))
		require.Equal(t, params.BeaconConfig().MinActivationBalance*2, st.Balances()[0])
	})

	t.Run("one valid one with invalid signature deposit", func(t *testing.T) {
		st := stateWithActiveBalanceETH(t, 0)
		require.Equal(t, 0, len(st.Validators()))
		require.Equal(t, 0, len(st.Balances()))
		sk, err := bls.RandKey()
		require.NoError(t, err)
		wc := make([]byte, 32)
		wc[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
		wc[31] = byte(0)
		validDep := stateTesting.GeneratePendingDeposit(t, sk, params.BeaconConfig().MinActivationBalance, bytesutil.ToBytes32(wc), 0)
		invalidSigDep := stateTesting.GeneratePendingDeposit(t, sk, params.BeaconConfig().MinActivationBalance, bytesutil.ToBytes32(wc), 0)
		invalidSigDep.Signature = make([]byte, 96)
		deps := []*eth.PendingDeposit{validDep, invalidSigDep}
		require.NoError(t, electra.BatchProcessNewPendingDeposits(t.Context(), st, deps))
		require.Equal(t, 1, len(st.Validators()))
		require.Equal(t, 1, len(st.Balances()))
		require.Equal(t, 2*params.BeaconConfig().MinActivationBalance, st.Balances()[0])
	})
}

func TestProcessDeposit_Electra_Simple(t *testing.T) {
	deps, _, err := util.DeterministicDepositsAndKeysSameValidator(3)
	require.NoError(t, err)
	eth1Data, err := util.DeterministicEth1Data(len(deps))
	require.NoError(t, err)
	registry := []*eth.Validator{
		{
			PublicKey:             []byte{1},
			WithdrawalCredentials: []byte{1, 2, 3},
		},
	}
	balances := []uint64{0}
	st, err := state_native.New(&eth.BeaconStateElectra{
		Validators: registry,
		Balances:   balances,
		Eth1Data:   eth1Data,
		Fork: &eth.Fork{
			PreviousVersion: params.BeaconConfig().ElectraForkVersion,
			CurrentVersion:  params.BeaconConfig().ElectraForkVersion,
		},
	})
	require.NoError(t, err)
	pdSt, err := electra.ProcessDeposits(t.Context(), st, deps)
	require.NoError(t, err)
	pbd, err := pdSt.PendingDeposits()
	require.NoError(t, err)
	require.Equal(t, params.BeaconConfig().MinActivationBalance, pbd[2].Amount)
	require.Equal(t, 3, len(pbd))
}

func TestProcessDeposit_SkipsInvalidDeposit(t *testing.T) {
	// Same test settings as in TestProcessDeposit_AddsNewValidatorDeposit, except that we use an invalid signature
	dep, _, err := util.DeterministicDepositsAndKeys(1)
	require.NoError(t, err)
	dep[0].Data.Signature = make([]byte, 96)
	dt, _, err := util.DepositTrieFromDeposits(dep)
	require.NoError(t, err)
	root, err := dt.HashTreeRoot()
	require.NoError(t, err)
	eth1Data := &eth.Eth1Data{
		DepositRoot:  root[:],
		DepositCount: 1,
	}
	registry := []*eth.Validator{
		{
			PublicKey:             []byte{1},
			WithdrawalCredentials: []byte{1, 2, 3},
		},
	}
	balances := []uint64{0}
	beaconState, err := state_native.New(&eth.BeaconStateElectra{
		Validators: registry,
		Balances:   balances,
		Eth1Data:   eth1Data,
		Fork: &eth.Fork{
			PreviousVersion: params.BeaconConfig().GenesisForkVersion,
			CurrentVersion:  params.BeaconConfig().GenesisForkVersion,
		},
	})
	require.NoError(t, err)
	newState, err := electra.ProcessDeposit(beaconState, dep[0], false)
	require.NoError(t, err, "Expected invalid block deposit to be ignored without error")

	if newState.Eth1DepositIndex() != 1 {
		t.Errorf(
			"Expected Eth1DepositIndex to be increased by 1 after processing an invalid deposit, received change: %v",
			newState.Eth1DepositIndex(),
		)
	}
	if len(newState.Validators()) != 1 {
		t.Errorf("Expected validator list to have length 1, received: %v", len(newState.Validators()))
	}
	if len(newState.Balances()) != 1 {
		t.Errorf("Expected validator balances list to have length 1, received: %v", len(newState.Balances()))
	}
	if newState.Balances()[0] != 0 {
		t.Errorf("Expected validator balance at index 0 to stay 0, received: %v", newState.Balances()[0])
	}
}

func TestApplyDeposit_TopUps_WithBadSignature(t *testing.T) {
	st, _ := util.DeterministicGenesisStateElectra(t, 3)
	sk, err := bls.RandKey()
	require.NoError(t, err)
	withdrawalCred := make([]byte, 32)
	withdrawalCred[0] = params.BeaconConfig().CompoundingWithdrawalPrefixByte
	topUpAmount := uint64(1234)
	depositData := &eth.Deposit_Data{
		PublicKey:             sk.PublicKey().Marshal(),
		Amount:                topUpAmount,
		WithdrawalCredentials: withdrawalCred,
		Signature:             make([]byte, fieldparams.BLSSignatureLength),
	}
	vals := st.Validators()
	vals[0].PublicKey = sk.PublicKey().Marshal()
	vals[0].WithdrawalCredentials[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
	require.NoError(t, st.SetValidators(vals))
	adSt, err := electra.ApplyDeposit(st, depositData, false)
	require.NoError(t, err)
	pbd, err := adSt.PendingDeposits()
	require.NoError(t, err)
	require.Equal(t, 1, len(pbd))
	require.Equal(t, topUpAmount, pbd[0].Amount)
}

// stateWithActiveBalanceETH generates a mock beacon state given a balance in eth
func stateWithActiveBalanceETH(t *testing.T, balETH uint64) state.BeaconState {
	gwei := balETH * 1_000_000_000
	balPerVal := params.BeaconConfig().MinActivationBalance
	numVals := gwei / balPerVal

	vals := make([]*eth.Validator, numVals)
	bals := make([]uint64, numVals)
	for i := range numVals {
		wc := make([]byte, 32)
		wc[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
		wc[31] = byte(i)
		vals[i] = &eth.Validator{
			ActivationEpoch:       0,
			ExitEpoch:             params.BeaconConfig().FarFutureEpoch,
			EffectiveBalance:      balPerVal,
			WithdrawalCredentials: wc,
			WithdrawableEpoch:     params.BeaconConfig().FarFutureEpoch,
		}
		bals[i] = balPerVal
	}
	st, err := state_native.NewUnsafe(&eth.BeaconStateElectra{
		Slot:       10 * params.BeaconConfig().SlotsPerEpoch,
		Validators: vals,
		Balances:   bals,
		Fork: &eth.Fork{
			CurrentVersion: params.BeaconConfig().ElectraForkVersion,
		},
	})
	require.NoError(t, err)
	// set some fake finalized checkpoint
	require.NoError(t, st.SetFinalizedCheckpoint(&eth.Checkpoint{
		Epoch: 0,
		Root:  make([]byte, 32),
	}))
	return st
}

// stateWithPendingDeposits with pending deposits and existing ethbalance
func stateWithPendingDeposits(t *testing.T, balETH uint64, numDeposits, amount uint64) state.BeaconState {
	st := stateWithActiveBalanceETH(t, balETH)
	deps := make([]*eth.PendingDeposit, numDeposits)
	validators := st.Validators()
	for i := 0; i < len(deps); i += 1 {
		sk, err := bls.RandKey()
		require.NoError(t, err)
		wc := make([]byte, 32)
		wc[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
		wc[31] = byte(i)
		validators[i].PublicKey = sk.PublicKey().Marshal()
		validators[i].WithdrawalCredentials = wc
		deps[i] = stateTesting.GeneratePendingDeposit(t, sk, amount, bytesutil.ToBytes32(wc), 0)
	}
	require.NoError(t, st.SetValidators(validators))
	require.NoError(t, st.SetPendingDeposits(deps))
	return st
}

func TestApplyPendingDeposit_TopUp(t *testing.T) {
	excessBalance := uint64(100)
	st := stateWithActiveBalanceETH(t, 32)
	validators := st.Validators()
	sk, err := bls.RandKey()
	require.NoError(t, err)
	wc := make([]byte, 32)
	wc[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
	wc[31] = byte(0)
	validators[0].PublicKey = sk.PublicKey().Marshal()
	validators[0].WithdrawalCredentials = wc
	dep := stateTesting.GeneratePendingDeposit(t, sk, excessBalance, bytesutil.ToBytes32(wc), 0)
	require.NoError(t, st.SetValidators(validators))

	require.NoError(t, electra.ApplyPendingDeposit(t.Context(), st, dep))

	b, err := st.BalanceAtIndex(0)
	require.NoError(t, err)
	require.Equal(t, params.BeaconConfig().MinActivationBalance+uint64(excessBalance), b)
}

func TestApplyPendingDeposit_UnknownKey(t *testing.T) {
	st := stateWithActiveBalanceETH(t, 0)
	sk, err := bls.RandKey()
	require.NoError(t, err)
	wc := make([]byte, 32)
	wc[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
	wc[31] = byte(0)
	dep := stateTesting.GeneratePendingDeposit(t, sk, params.BeaconConfig().MinActivationBalance, bytesutil.ToBytes32(wc), 0)
	require.Equal(t, 0, len(st.Validators()))
	require.NoError(t, electra.ApplyPendingDeposit(t.Context(), st, dep))
	// activates new validator
	require.Equal(t, 1, len(st.Validators()))
	b, err := st.BalanceAtIndex(0)
	require.NoError(t, err)
	require.Equal(t, params.BeaconConfig().MinActivationBalance, b)
}

func TestApplyPendingDeposit_InvalidSignature(t *testing.T) {
	st := stateWithActiveBalanceETH(t, 0)

	sk, err := bls.RandKey()
	require.NoError(t, err)
	wc := make([]byte, 32)
	wc[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
	wc[31] = byte(0)
	dep := &eth.PendingDeposit{
		PublicKey:             sk.PublicKey().Marshal(),
		WithdrawalCredentials: wc,
		Amount:                100,
	}
	require.Equal(t, 0, len(st.Validators()))
	require.NoError(t, electra.ApplyPendingDeposit(t.Context(), st, dep))
	// no validator added
	require.Equal(t, 0, len(st.Validators()))
	// no topup either
	require.Equal(t, 0, len(st.Balances()))
}

// hezeStateWithActiveBalanceETH is stateWithActiveBalanceETH for a Heze state, where EIP-8365 applies.
func hezeStateWithActiveBalanceETH(t *testing.T, balETH uint64) state.BeaconState {
	base := stateWithActiveBalanceETH(t, balETH)
	st, err := util.NewBeaconStateHeze(func(s *eth.BeaconStateHeze) error {
		s.Slot = base.Slot()
		s.Validators = base.Validators()
		s.Balances = base.Balances()
		return nil
	})
	require.NoError(t, err)
	return st
}

func TestApplyPendingDeposit_EIP8365(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.HezeForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	var blsCreds [32]byte
	blsCreds[0] = params.BeaconConfig().BLSWithdrawalPrefixByte

	t.Run("new validator with BLS credentials is not created", func(t *testing.T) {
		st := hezeStateWithActiveBalanceETH(t, 0)
		sk, err := bls.RandKey()
		require.NoError(t, err)
		// The signature is valid, so the deposit can only be skipped by the EIP-8365 check.
		dep := stateTesting.GeneratePendingDeposit(t, sk, params.BeaconConfig().MinActivationBalance, blsCreds, 0)
		require.NoError(t, electra.ApplyPendingDeposit(t.Context(), st, dep))
		require.Equal(t, 0, len(st.Validators()))
		require.Equal(t, 0, len(st.Balances()))
	})

	t.Run("top-up to existing validator with BLS credentials is applied", func(t *testing.T) {
		excessBalance := uint64(100)
		st := hezeStateWithActiveBalanceETH(t, 32)
		sk, err := bls.RandKey()
		require.NoError(t, err)
		validators := st.Validators()
		validators[0].PublicKey = sk.PublicKey().Marshal()
		validators[0].WithdrawalCredentials = blsCreds[:]
		require.NoError(t, st.SetValidators(validators))
		dep := stateTesting.GeneratePendingDeposit(t, sk, excessBalance, blsCreds, 0)
		require.NoError(t, electra.ApplyPendingDeposit(t.Context(), st, dep))
		b, err := st.BalanceAtIndex(0)
		require.NoError(t, err)
		require.Equal(t, params.BeaconConfig().MinActivationBalance+excessBalance, b)
	})

	t.Run("new validator with BLS credentials is created before Heze", func(t *testing.T) {
		st := stateWithActiveBalanceETH(t, 0)
		sk, err := bls.RandKey()
		require.NoError(t, err)
		dep := stateTesting.GeneratePendingDeposit(t, sk, params.BeaconConfig().MinActivationBalance, blsCreds, 0)
		require.NoError(t, electra.ApplyPendingDeposit(t.Context(), st, dep))
		require.Equal(t, 1, len(st.Validators()))
	})
}

func TestProcessPendingDeposits_EIP8365(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.HezeForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	var blsCreds, execCreds [32]byte
	blsCreds[0] = params.BeaconConfig().BLSWithdrawalPrefixByte
	execCreds[0] = params.BeaconConfig().ETH1AddressWithdrawalPrefixByte
	minActivationBalance := params.BeaconConfig().MinActivationBalance
	smallAmount := params.BeaconConfig().EffectiveBalanceIncrement

	process := func(t *testing.T, st state.BeaconState, deps ...*eth.PendingDeposit) {
		require.NoError(t, st.SetPendingDeposits(deps))
		tab, err := helpers.TotalActiveBalance(t.Context(), st)
		require.NoError(t, err)
		require.NoError(t, electra.ProcessPendingDeposits(t.Context(), st, primitives.Gwei(tab)))
		// Every deposit leaves the queue, including the skipped ones.
		remaining, err := st.PendingDeposits()
		require.NoError(t, err)
		require.Equal(t, 0, len(remaining))
	}

	t.Run("new validator with BLS credentials is not created", func(t *testing.T) {
		st := hezeStateWithActiveBalanceETH(t, 0)
		blsKey, err := bls.RandKey()
		require.NoError(t, err)
		execKey, err := bls.RandKey()
		require.NoError(t, err)
		process(t, st,
			stateTesting.GeneratePendingDeposit(t, blsKey, minActivationBalance, blsCreds, 0),
			stateTesting.GeneratePendingDeposit(t, execKey, minActivationBalance, execCreds, 0),
		)
		// Only the validator with execution credentials is created.
		require.Equal(t, 1, len(st.Validators()))
		require.DeepEqual(t, execKey.PublicKey().Marshal(), st.Validators()[0].PublicKey)
	})

	t.Run("BLS credential top-up to a validator created earlier in the epoch is applied", func(t *testing.T) {
		st := hezeStateWithActiveBalanceETH(t, 0)
		sk, err := bls.RandKey()
		require.NoError(t, err)
		topUpAmount := uint64(1_000_000_000)
		process(t, st,
			stateTesting.GeneratePendingDeposit(t, sk, minActivationBalance, execCreds, 0),
			stateTesting.GeneratePendingDeposit(t, sk, topUpAmount, blsCreds, 0),
		)
		// The first deposit creates the validator, so the second is a top-up rather than a new validator.
		require.Equal(t, 1, len(st.Validators()))
		b, err := st.BalanceAtIndex(0)
		require.NoError(t, err)
		require.Equal(t, minActivationBalance+topUpAmount, b)
	})

	t.Run("invalid signature in the batch falls back to individual verification", func(t *testing.T) {
		st := hezeStateWithActiveBalanceETH(t, 0)
		validKey, err := bls.RandKey()
		require.NoError(t, err)
		invalidSigKey, err := bls.RandKey()
		require.NoError(t, err)
		blsKey, err := bls.RandKey()
		require.NoError(t, err)
		// An invalid signature on a deposit with execution credentials fails the batch verification.
		invalidSigDep := stateTesting.GeneratePendingDeposit(t, invalidSigKey, smallAmount, execCreds, 0)
		invalidSigDep.Signature = make([]byte, fieldparams.BLSSignatureLength)
		process(t, st,
			stateTesting.GeneratePendingDeposit(t, validKey, minActivationBalance, execCreds, 0),
			invalidSigDep,
			stateTesting.GeneratePendingDeposit(t, blsKey, smallAmount, blsCreds, 0),
			stateTesting.GeneratePendingDeposit(t, validKey, smallAmount, blsCreds, 0),
		)
		// Only the deposit with execution credentials and a valid signature creates a validator.
		require.Equal(t, 1, len(st.Validators()))
		require.DeepEqual(t, validKey.PublicKey().Marshal(), st.Validators()[0].PublicKey)
		// The last deposit has BLS credentials, and tops up the validator created by the first one.
		b, err := st.BalanceAtIndex(0)
		require.NoError(t, err)
		require.Equal(t, minActivationBalance+smallAmount, b)
	})

	t.Run("deposit with BLS credentials and an invalid signature is skipped", func(t *testing.T) {
		st := hezeStateWithActiveBalanceETH(t, 0)
		validKey, err := bls.RandKey()
		require.NoError(t, err)
		blsKey, err := bls.RandKey()
		require.NoError(t, err)
		blsInvalidSigDep := stateTesting.GeneratePendingDeposit(t, blsKey, smallAmount, blsCreds, 0)
		blsInvalidSigDep.Signature = make([]byte, fieldparams.BLSSignatureLength)
		process(t, st,
			stateTesting.GeneratePendingDeposit(t, validKey, minActivationBalance, execCreds, 0),
			blsInvalidSigDep,
		)
		// The deposit with BLS credentials is skipped, and the other one still creates a validator.
		require.Equal(t, 1, len(st.Validators()))
		require.DeepEqual(t, validKey.PublicKey().Marshal(), st.Validators()[0].PublicKey)
	})

	t.Run("batch with only BLS credentials creates no validator", func(t *testing.T) {
		st := hezeStateWithActiveBalanceETH(t, 0)
		blsKey, err := bls.RandKey()
		require.NoError(t, err)
		blsInvalidSigKey, err := bls.RandKey()
		require.NoError(t, err)
		blsInvalidSigDep := stateTesting.GeneratePendingDeposit(t, blsInvalidSigKey, smallAmount, blsCreds, 0)
		blsInvalidSigDep.Signature = make([]byte, fieldparams.BLSSignatureLength)
		process(t, st,
			stateTesting.GeneratePendingDeposit(t, blsKey, smallAmount, blsCreds, 0),
			blsInvalidSigDep,
		)
		// No signature is left to verify, and every deposit is skipped.
		require.Equal(t, 0, len(st.Validators()))
	})
}

func TestPendingDeposits_EIP8365_SlotDecidesAcrossTheFork(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.HezeForkEpoch = 1
	params.OverrideBeaconConfig(cfg)
	forkSlot := cfg.SlotsPerEpoch
	var blsCreds [32]byte
	blsCreds[0] = cfg.BLSWithdrawalPrefixByte

	newState := func(t *testing.T) state.BeaconState {
		st := hezeStateWithActiveBalanceETH(t, 0)
		require.NoError(t, st.SetSlot(4*cfg.SlotsPerEpoch))
		require.NoError(t, st.SetFinalizedCheckpoint(&eth.Checkpoint{Epoch: 2, Root: make([]byte, 32)}))
		return st
	}
	beforeKey, err := bls.RandKey()
	require.NoError(t, err)
	badSigKey, err := bls.RandKey()
	require.NoError(t, err)
	afterKey, err := bls.RandKey()
	require.NoError(t, err)
	before := stateTesting.GeneratePendingDeposit(t, beforeKey, cfg.MinActivationBalance, blsCreds, forkSlot-1)
	badSig := stateTesting.GeneratePendingDeposit(t, badSigKey, cfg.EffectiveBalanceIncrement, blsCreds, forkSlot-1)
	badSig.Signature = make([]byte, fieldparams.BLSSignatureLength)
	after := stateTesting.GeneratePendingDeposit(t, afterKey, cfg.MinActivationBalance, blsCreds, forkSlot)

	requireOnlyBefore := func(t *testing.T, st state.BeaconState) {
		require.Equal(t, 1, len(st.Validators()))
		require.DeepEqual(t, beforeKey.PublicKey().Marshal(), st.Validators()[0].PublicKey)
		require.DeepEqual(t, blsCreds[:], st.Validators()[0].WithdrawalCredentials)
	}

	t.Run("ApplyPendingDeposit", func(t *testing.T) {
		st := newState(t)
		for _, dep := range []*eth.PendingDeposit{before, badSig, after} {
			require.NoError(t, electra.ApplyPendingDeposit(t.Context(), st, dep))
		}
		requireOnlyBefore(t, st)
	})

	for _, tt := range []struct {
		name string
		deps []*eth.PendingDeposit
	}{
		{"batch with valid signatures", []*eth.PendingDeposit{before, after}},
		{"batch with an invalid signature", []*eth.PendingDeposit{before, badSig, after}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st := newState(t)
			require.NoError(t, st.SetPendingDeposits(tt.deps))
			tab, err := helpers.TotalActiveBalance(t.Context(), st)
			require.NoError(t, err)
			require.NoError(t, electra.ProcessPendingDeposits(t.Context(), st, primitives.Gwei(tab)))
			remaining, err := st.PendingDeposits()
			require.NoError(t, err)
			require.Equal(t, 0, len(remaining))
			requireOnlyBefore(t, st)
		})
	}
}
