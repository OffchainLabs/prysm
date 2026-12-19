package electra_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/epoch/precompute"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	stateTesting "github.com/OffchainLabs/prysm/v7/beacon-chain/state/testing"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestFrozenSkipMatchesFullWalk(t *testing.T) {
	helpers.ClearCache()
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.ElectraForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	const currentEpoch = primitives.Epoch(10)
	gwei := cfg.EffectiveBalanceIncrement

	st, _ := util.DeterministicGenesisStateElectra(t, 16)
	require.NoError(t, st.SetSlot(primitives.Slot(currentEpoch)*cfg.SlotsPerEpoch+cfg.SlotsPerEpoch-1))
	require.NoError(t, st.SetFinalizedCheckpoint(&ethpb.Checkpoint{Epoch: currentEpoch - 2, Root: make([]byte, 32)}))
	require.NoError(t, st.UpdateSlashingsAtIndex(0, 32*gwei))

	set := func(idx primitives.ValidatorIndex, balance uint64, f func(v *ethpb.Validator)) {
		v, err := st.ValidatorAtIndex(idx)
		require.NoError(t, err)
		f(v)
		require.NoError(t, st.UpdateValidatorAtIndex(idx, v))
		require.NoError(t, st.UpdateBalancesAtIndex(idx, balance))
	}
	frozen := func(v *ethpb.Validator) {
		v.ExitEpoch, v.WithdrawableEpoch, v.EffectiveBalance = 1, 2, 0
	}
	const (
		frozenIdx = iota + 1
		frozenToppedUpIdx
		frozenSlashedIdx
		neverActivatedIdx
		slashedAtPenaltyEpochIdx
		queueIdx
		ejectIdx
		sweptIdx
		withdrawableNotExitedIdx
	)
	set(frozenIdx, 0, frozen)
	set(frozenToppedUpIdx, 5*gwei, frozen)
	set(frozenSlashedIdx, 0, func(v *ethpb.Validator) {
		frozen(v)
		v.Slashed = true
	})
	set(neverActivatedIdx, 0, func(v *ethpb.Validator) {
		frozen(v)
		v.ActivationEligibilityEpoch, v.ActivationEpoch = 0, cfg.FarFutureEpoch
	})
	set(slashedAtPenaltyEpochIdx, 32*gwei, func(v *ethpb.Validator) {
		v.Slashed = true
		v.ExitEpoch, v.WithdrawableEpoch = 5, currentEpoch+cfg.EpochsPerSlashingsVector/2
	})
	set(queueIdx, 32*gwei, func(v *ethpb.Validator) {
		v.ActivationEligibilityEpoch, v.ActivationEpoch = cfg.FarFutureEpoch, cfg.FarFutureEpoch
	})
	set(ejectIdx, cfg.EjectionBalance, func(v *ethpb.Validator) {
		v.EffectiveBalance = cfg.EjectionBalance
	})
	set(sweptIdx, 0, func(v *ethpb.Validator) {
		v.ExitEpoch, v.WithdrawableEpoch = 1, 2
	})

	set(withdrawableNotExitedIdx, 0, func(v *ethpb.Validator) {
		frozen(v)
		v.ExitEpoch = cfg.FarFutureEpoch
	})

	vp, _, err := electra.InitializePrecomputeValidators(t.Context(), st)
	require.NoError(t, err)
	for idx, want := range map[int]bool{
		0: false, frozenIdx: true, frozenToppedUpIdx: true, frozenSlashedIdx: true, neverActivatedIdx: false,
		slashedAtPenaltyEpochIdx: false, queueIdx: false, ejectIdx: false, sweptIdx: false, withdrawableNotExitedIdx: false,
	} {
		require.Equal(t, want, vp[idx].IsFrozen, "validator %d", idx)
	}

	steps := map[string]func(st state.BeaconState, vp []precompute.Validator) error{
		"registry updates": func(st state.BeaconState, vp []precompute.Validator) error {
			return electra.ProcessRegistryUpdates(t.Context(), st, vp)
		},
		"effective balance updates": func(st state.BeaconState, vp []precompute.Validator) error {
			return electra.ProcessEffectiveBalanceUpdates(st, vp)
		},
	}
	preRoot, err := st.HashTreeRoot(t.Context())
	require.NoError(t, err)
	for name, step := range steps {
		t.Run(name, func(t *testing.T) {
			skipped, full := st.Copy(), st.Copy()
			require.NoError(t, step(skipped, vp))
			require.NoError(t, step(full, nil))
			skippedRoot, err := skipped.HashTreeRoot(t.Context())
			require.NoError(t, err)
			fullRoot, err := full.HashTreeRoot(t.Context())
			require.NoError(t, err)
			require.Equal(t, fullRoot, skippedRoot)
			require.NotEqual(t, preRoot, skippedRoot)
		})
	}

	t.Run("topped up frozen validator gets an effective balance", func(t *testing.T) {
		s := st.Copy()
		require.NoError(t, electra.ProcessEffectiveBalanceUpdates(s, vp))
		v, err := s.ValidatorAtIndexReadOnly(frozenToppedUpIdx)
		require.NoError(t, err)
		require.Equal(t, 5*gwei, v.EffectiveBalance())
		v, err = s.ValidatorAtIndexReadOnly(sweptIdx)
		require.NoError(t, err)
		require.Equal(t, uint64(0), v.EffectiveBalance())
	})
}

func TestProcessEpoch_FrozenValidatorTopUpAndNewValidator(t *testing.T) {
	helpers.ClearCache()
	cfg := params.BeaconConfig()
	const currentEpoch = primitives.Epoch(10)
	const frozenIdx = primitives.ValidatorIndex(1)
	gwei := cfg.EffectiveBalanceIncrement

	st, _ := util.DeterministicGenesisStateElectra(t, 16)
	require.NoError(t, st.SetSlot(primitives.Slot(currentEpoch)*cfg.SlotsPerEpoch+cfg.SlotsPerEpoch-1))
	require.NoError(t, st.SetFinalizedCheckpoint(&ethpb.Checkpoint{Epoch: currentEpoch - 2, Root: make([]byte, 32)}))

	v, err := st.ValidatorAtIndex(frozenIdx)
	require.NoError(t, err)
	v.ExitEpoch, v.WithdrawableEpoch, v.EffectiveBalance = 1, 2, 0
	require.NoError(t, st.UpdateValidatorAtIndex(frozenIdx, v))
	require.NoError(t, st.UpdateBalancesAtIndex(frozenIdx, 0))

	sk, err := bls.RandKey()
	require.NoError(t, err)
	withdrawalCredentials := make([]byte, 32)
	withdrawalCredentials[0] = cfg.ETH1AddressWithdrawalPrefixByte
	require.NoError(t, st.SetPendingDeposits([]*ethpb.PendingDeposit{
		{
			PublicKey:             v.PublicKey,
			WithdrawalCredentials: v.WithdrawalCredentials,
			Amount:                5 * gwei,
			Signature:             make([]byte, 96),
		},
		stateTesting.GeneratePendingDeposit(t, sk, cfg.MinActivationBalance, bytesutil.ToBytes32(withdrawalCredentials), 0),
	}))

	require.NoError(t, electra.ProcessEpoch(t.Context(), st))

	require.Equal(t, 17, st.NumValidators())
	got, err := st.ValidatorAtIndexReadOnly(frozenIdx)
	require.NoError(t, err)
	require.Equal(t, 5*gwei, got.EffectiveBalance())
	got, err = st.ValidatorAtIndexReadOnly(16)
	require.NoError(t, err)
	require.Equal(t, cfg.MinActivationBalance, got.EffectiveBalance())
}
