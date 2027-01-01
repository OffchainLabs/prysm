package transition_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

const upgradeTestEpoch = primitives.Epoch(4)

// A Heze state at the start of epoch 4, finalized at epoch 2, whose 64 validators all registered an XMSS key at slot 0.
func upgradedHezeState(t *testing.T, edit func(s *ethpb.BeaconStateHeze)) state.BeaconState {
	helpers.ClearCache()
	cfg := params.BeaconConfig()
	pre, err := util.NewBeaconStateHeze(func(s *ethpb.BeaconStateHeze) error {
		s.Slot = cfg.SlotsPerEpoch.Mul(uint64(upgradeTestEpoch))
		s.FinalizedCheckpoint.Epoch = 2
		s.Validators = make([]*ethpb.Validator, 64)
		s.Balances = make([]uint64, len(s.Validators))
		s.InactivityScores = make([]uint64, len(s.Validators))
		s.PreviousEpochParticipation = make([]byte, len(s.Validators))
		s.CurrentEpochParticipation = make([]byte, len(s.Validators))
		s.ValidatorPqRegistrations = make([]*ethpb.ValidatorPQRegistration, len(s.Validators))
		for i := range s.Validators {
			pubkey := make([]byte, 48)
			pubkey[0], pubkey[47] = byte(i), 1
			credentials := make([]byte, 32)
			credentials[0], credentials[31] = cfg.ETH1AddressWithdrawalPrefixByte, byte(i)
			s.Validators[i] = &ethpb.Validator{
				PublicKey:             pubkey,
				WithdrawalCredentials: credentials,
				EffectiveBalance:      cfg.MinActivationBalance,
				ExitEpoch:             cfg.FarFutureEpoch,
				WithdrawableEpoch:     cfg.FarFutureEpoch,
			}
			s.Balances[i] = cfg.MinActivationBalance
			pqData := make([]byte, 80)
			pqData[0], pqData[1], pqData[40] = byte(i), 2, byte(i)
			s.ValidatorPqRegistrations[i] = &ethpb.ValidatorPQRegistration{
				ValidatorIndex: primitives.ValidatorIndex(i),
				TargetIndex:    primitives.ValidatorIndex(i),
				PqData:         pqData,
				SweepThreshold: make([]byte, 2),
			}
		}
		edit(s)
		return nil
	})
	require.NoError(t, err)
	post, err := gloas.UpgradeToIzar(t.Context(), pre)
	require.NoError(t, err)
	require.Equal(t, version.Izar, post.Version())
	return post
}

func TestUpgradeToIzar_SweepThreshold(t *testing.T) {
	cfg := params.BeaconConfig()
	gwei := func(eth uint64) uint64 { return eth * cfg.EffectiveBalanceIncrement }
	post := upgradedHezeState(t, func(s *ethpb.BeaconStateHeze) {
		s.ValidatorPqRegistrations[1].SweepThreshold = bytesutil.Bytes2(100)
		s.ValidatorPqRegistrations[2].SweepThreshold = bytesutil.Bytes2(cfg.MaxEffectiveBalanceIzar / cfg.EffectiveBalanceIncrement)
		s.ValidatorPqRegistrations[3].SweepThreshold = bytesutil.Bytes2(cfg.MaxEffectiveBalanceIzar/cfg.EffectiveBalanceIncrement + 1)
		s.ValidatorPqRegistrations[4].SweepThreshold = bytesutil.Bytes2(cfg.MinActivationBalance/cfg.EffectiveBalanceIncrement - 1)
		s.Validators[5].WithdrawalCredentials[0] = cfg.CompoundingWithdrawalPrefixByte
	})
	want := map[primitives.ValidatorIndex]uint64{
		0: cfg.MinActivationBalance,
		1: gwei(100),
		2: cfg.MaxEffectiveBalanceIzar,
		3: cfg.MinActivationBalance,
		4: cfg.MinActivationBalance,
		5: cfg.MaxEffectiveBalanceElectra,
	}
	for idx, threshold := range want {
		val, err := post.ValidatorAtIndexReadOnly(idx)
		require.NoError(t, err)
		require.Equal(t, threshold, val.MaxEffectiveBalance(), "validator %d", idx)
	}
}

func TestUpgradeToIzar_RegisteredDerivedKeyIsLegacy(t *testing.T) {
	cfg := params.BeaconConfig()
	post := upgradedHezeState(t, func(s *ethpb.BeaconStateHeze) {
		copy(s.ValidatorPqRegistrations[7].PqData, s.Validators[7].PublicKey[:40])
	})
	val, err := post.ValidatorAtIndexReadOnly(7)
	require.NoError(t, err)
	require.Equal(t, upgradeTestEpoch, val.ExitEpoch())
	require.Equal(t, upgradeTestEpoch+cfg.UnregisteredValidatorWithdrawabilityDelay, val.WithdrawableEpoch())

	val, err = post.ValidatorAtIndexReadOnly(8)
	require.NoError(t, err)
	require.Equal(t, cfg.FarFutureEpoch, val.ExitEpoch())
}

func TestUpgradeToIzar_ConsolidationLeavesPendingWithdrawalsBehind(t *testing.T) {
	cfg := params.BeaconConfig()
	eth := cfg.EffectiveBalanceIncrement
	post := upgradedHezeState(t, func(s *ethpb.BeaconStateHeze) {
		s.ValidatorPqRegistrations[10].TargetIndex = 11
		s.ValidatorPqRegistrations[11].SweepThreshold = bytesutil.Bytes2(100)
		s.PendingPartialWithdrawals = []*ethpb.PendingPartialWithdrawal{
			{Index: 10, Amount: eth},
			{Index: 12, Amount: eth},
			{Index: 10, Amount: 2 * eth},
		}
	})
	balances := post.Balances()
	require.Equal(t, 3*eth, balances[10])
	require.Equal(t, 2*cfg.MinActivationBalance-3*eth, balances[11])

	// Validator 10 registered no key for itself, so it exits and its pending withdrawals are dropped.
	withdrawals, err := post.PendingPartialWithdrawals()
	require.NoError(t, err)
	require.Equal(t, 1, len(withdrawals))
	require.Equal(t, primitives.ValidatorIndex(12), withdrawals[0].Index)
}

func TestUpgradeToIzar_Builders(t *testing.T) {
	cfg := params.BeaconConfig()
	builder := func(id byte, withdrawable primitives.Epoch) *ethpb.Builder {
		pubkey := make([]byte, 48)
		pubkey[0], pubkey[47] = id, 3
		return &ethpb.Builder{
			Pubkey:            pubkey,
			Version:           []byte{0},
			ExecutionAddress:  make([]byte, 20),
			Balance:           primitives.Gwei(cfg.MinActivationBalance),
			WithdrawableEpoch: withdrawable,
		}
	}
	pqData := make([]byte, 40)
	pqData[0] = 9
	post := upgradedHezeState(t, func(s *ethpb.BeaconStateHeze) {
		s.Builders = []*ethpb.Builder{
			builder(0, cfg.FarFutureEpoch),
			builder(1, cfg.FarFutureEpoch),
			builder(2, upgradeTestEpoch-1),
			builder(3, upgradeTestEpoch+1),
		}
		s.BuilderPqRegistrations = []*ethpb.BuilderPQRegistration{{BuilderPubkey: s.Builders[0].Pubkey, PqData: pqData}}
	})
	want := []struct {
		pubkey       []byte
		withdrawable primitives.Epoch
	}{
		{pqData, cfg.FarFutureEpoch},
		{builder(1, 0).Pubkey[:40], upgradeTestEpoch},
		{builder(2, 0).Pubkey[:40], upgradeTestEpoch - 1},
		{builder(3, 0).Pubkey[:40], upgradeTestEpoch},
	}
	for i, w := range want {
		got, err := post.Builder(primitives.BuilderIndex(i))
		require.NoError(t, err)
		padded := stateutil.PadXMSSPubkey(w.pubkey)
		require.DeepEqual(t, padded[:], got.Pubkey, "builder %d", i)
		require.Equal(t, w.withdrawable, got.WithdrawableEpoch, "builder %d", i)
	}
}
