package stategen

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	testDB "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	doublylinkedtree "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/doubly-linked-tree"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

const coreTestBalance = uint64(32_000_000_000)

// An Izar state in epoch 1 whose core is validators 0 to 3 in epoch 1 and validators 4 and 5 in epoch 2, with validator 2 slashed.
func izarStateWithCores(t *testing.T) state.BeaconState {
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(8, coreTestBalance), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = params.BeaconConfig().SlotsPerEpoch + 1
		for i, v := range s.Validators {
			v.PublicKey[0] = byte(i + 1)
		}
		s.Validators[2].Slashed = true
		s.AttestingSets[1] = &ethpb.AttestingSet{Epoch: 1, Core: []primitives.ValidatorIndex{0, 1, 2, 3}, Orbit: []primitives.ValidatorIndex{6}}
		s.AttestingSets[2] = &ethpb.AttestingSet{Epoch: 2, Core: []primitives.ValidatorIndex{4, 5}, Orbit: []primitives.ValidatorIndex{7}}
		return nil
	})
	require.NoError(t, err)
	return st
}

func canceledContext(t *testing.T) context.Context {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

func TestCoreBalances(t *testing.T) {
	st := izarStateWithCores(t)
	// A canceled context fails any slot processing, so these two epochs are read from the state as it is.
	ctx := canceledContext(t)

	balances, err := coreBalances(ctx, st, 1)
	require.NoError(t, err)
	require.DeepEqual(t, []uint64{coreTestBalance, coreTestBalance, 0, coreTestBalance, 0, 0, 0, 0}, balances)

	balances, err = coreBalances(ctx, st, 2)
	require.NoError(t, err)
	require.DeepEqual(t, []uint64{0, 0, 0, 0, coreTestBalance, coreTestBalance, 0, 0}, balances)

	_, err = coreBalances(ctx, st, 3)
	require.ErrorContains(t, "could not advance the state to the checkpoint epoch", err)
}

func TestCoreBalances_CrossesTheFork(t *testing.T) {
	helpers.ClearCache()
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.IzarForkEpoch = 4
	cfg.InitializeForkSchedule()
	params.OverrideBeaconConfig(cfg)
	forkStart := cfg.SlotsPerEpoch.Mul(uint64(cfg.IzarForkEpoch))

	pre, err := util.NewBeaconStateHeze(func(s *ethpb.BeaconStateHeze) error {
		s.Slot = forkStart - 1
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
		s.Validators[0].Slashed = true
		return nil
	})
	require.NoError(t, err)

	balances, err := coreBalances(t.Context(), pre, cfg.IzarForkEpoch)
	require.NoError(t, err)
	require.Equal(t, version.Heze, pre.Version())
	require.Equal(t, forkStart-1, pre.Slot())

	upgraded, err := ReplayProcessSlots(t.Context(), pre.Copy(), forkStart)
	require.NoError(t, err)
	require.Equal(t, version.Izar, upgraded.Version())
	set, err := upgraded.AttestingSet(cfg.IzarForkEpoch)
	require.NoError(t, err)
	require.NotEqual(t, 0, len(set.Core))
	want := make([]uint64, upgraded.NumValidators())
	var counted int
	for _, idx := range set.Core {
		val, err := upgraded.ValidatorAtIndexReadOnly(idx)
		require.NoError(t, err)
		if !val.Slashed() {
			want[idx] = val.EffectiveBalance()
			counted++
		}
	}
	require.NotEqual(t, 0, counted)
	require.DeepEqual(t, want, balances)
}

func TestActiveNonSlashedBalancesByRoot_IzarCore(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.IzarForkEpoch = 1
	params.OverrideBeaconConfig(cfg)

	service := New(testDB.SetupDB(t), doublylinkedtree.New())
	root := [32]byte{'a'}
	service.hotStateCache.put(root, izarStateWithCores(t))

	balances, err := service.ActiveNonSlashedBalancesByRoot(t.Context(), root, 1)
	require.NoError(t, err)
	require.DeepEqual(t, []uint64{coreTestBalance, coreTestBalance, 0, coreTestBalance, 0, 0, 0, 0}, balances)
}

func TestPopulatePubkeyCache_SkipsIzar(t *testing.T) {
	st := izarStateWithCores(t)
	require.NoError(t, populatePubkeyCache(canceledContext(t), st))
}
