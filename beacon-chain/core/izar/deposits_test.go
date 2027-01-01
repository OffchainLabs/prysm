package izar_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func pendingValidatorDeposit(key byte, maxEffectiveBalance, amount uint64, slot primitives.Slot) *ethpb.PendingValidatorDeposit {
	return &ethpb.PendingValidatorDeposit{
		Pubkey:              bytesutil.PadTo([]byte{key}, fieldparams.XMSSPubkeyLength),
		VrfRoot:             bytesutil.PadTo([]byte{key, 1}, fieldparams.VRFNodeLength),
		ExecutionAddress:    bytesutil.PadTo([]byte{key, 2}, fieldparams.FeeRecipientLength),
		MaxEffectiveBalance: maxEffectiveBalance,
		Amount:              amount,
		Slot:                slot,
	}
}

func TestProcessPendingDeposits(t *testing.T) {
	const gwei = 1_000_000_000
	cfg := params.BeaconConfig()
	deposits := []*ethpb.PendingValidatorDeposit{
		pendingValidatorDeposit(1, 40*gwei+1, 50*gwei+7, 0),
		pendingValidatorDeposit(2, cfg.MinActivationBalance-1, 33*gwei, 0),
		pendingValidatorDeposit(3, cfg.MaxEffectiveBalanceIzar+1, 32*gwei, 0),
		pendingValidatorDeposit(4, 32*gwei, gwei, 1),
	}
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(4, 32*gwei), func(s *ethpb.BeaconStateIzar) error {
		s.AttestingSets[0].Core = []primitives.ValidatorIndex{0, 1, 2, 3}
		s.PendingValidatorDeposits = deposits
		return nil
	})
	require.NoError(t, err)

	require.NoError(t, izar.ProcessPendingDeposits(st))

	got, ok := st.ToContainer().(*ethpb.BeaconStateIzar)
	require.Equal(t, true, ok)
	require.Equal(t, 7, len(got.Validators))
	require.DeepEqual(t, []uint64{50*gwei + 7, 33 * gwei, 32 * gwei}, got.Balances[4:])
	require.Equal(t, 7, len(got.InactivityScores))
	require.Equal(t, 7, len(got.PreviousEpochParticipation))
	require.Equal(t, 7, len(got.CurrentEpochParticipation))

	created := got.Validators[4]
	require.DeepEqual(t, []byte{stateutil.IzarValidatorVersion}, created.Version)
	require.DeepEqual(t, deposits[0].Pubkey, created.PublicKey)
	require.DeepEqual(t, deposits[0].VrfRoot, created.VrfRoot)
	require.DeepEqual(t, deposits[0].ExecutionAddress, created.ExecutionAddress)
	require.Equal(t, uint64(40*gwei), created.MaxEffectiveBalance)
	require.Equal(t, uint64(40*gwei), created.EffectiveBalance)
	require.Equal(t, false, created.Slashed)
	for _, epoch := range []primitives.Epoch{created.ActivationEligibilityEpoch, created.ActivationEpoch, created.ExitEpoch, created.WithdrawableEpoch} {
		require.Equal(t, cfg.FarFutureEpoch, epoch)
	}

	require.Equal(t, cfg.MaxEffectiveBalanceIzar, got.Validators[5].MaxEffectiveBalance)
	require.Equal(t, uint64(33*gwei), got.Validators[5].EffectiveBalance)
	require.Equal(t, cfg.MaxEffectiveBalanceIzar, got.Validators[6].MaxEffectiveBalance)

	t.Run("deposit after the finalized slot stays queued", func(t *testing.T) {
		require.Equal(t, 1, len(got.PendingValidatorDeposits))
		require.DeepEqual(t, deposits[3].Pubkey, got.PendingValidatorDeposits[0].Pubkey)
	})

	t.Run("later deposit to the same key tops up", func(t *testing.T) {
		require.NoError(t, st.SetPendingValidatorDeposits([]*ethpb.PendingValidatorDeposit{pendingValidatorDeposit(1, 0, 5*gwei, 0)}))
		require.NoError(t, izar.ProcessPendingDeposits(st))
		require.Equal(t, 7, st.NumValidators())
		balance, err := st.BalanceAtIndex(4)
		require.NoError(t, err)
		require.Equal(t, uint64(55*gwei+7), balance)
	})
}
