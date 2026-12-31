package gloas_test

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func TestUpgradeToPQ_SiblingBranchCommittees(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.PQForkEpoch = 3
	params.OverrideBeaconConfig(cfg)
	helpers.ClearCache()
	t.Cleanup(helpers.ClearCache)

	ctx := t.Context()
	forkSlot, err := slots.EpochStart(cfg.PQForkEpoch)
	require.NoError(t, err)

	const count = 256
	preState := func(lastRoot byte, firstRegistered primitives.ValidatorIndex) state.BeaconState {
		st, err := util.NewBeaconStateHeze(func(s *ethpb.BeaconStateHeze) error {
			s.Slot = forkSlot
			s.BlockRoots[forkSlot-1] = bytesutil.PadTo([]byte{lastRoot}, fieldparams.RootLength)
			for i := range primitives.ValidatorIndex(count) {
				pubkey := make([]byte, fieldparams.BLSPubkeyLength)
				binary.LittleEndian.PutUint64(pubkey, uint64(i)+1)
				credentials := make([]byte, fieldparams.RootLength)
				credentials[0] = cfg.ETH1AddressWithdrawalPrefixByte
				s.Validators = append(s.Validators, &ethpb.Validator{
					PublicKey:             pubkey,
					WithdrawalCredentials: credentials,
					EffectiveBalance:      cfg.MinActivationBalance,
					ExitEpoch:             cfg.FarFutureEpoch,
					WithdrawableEpoch:     cfg.FarFutureEpoch,
				})
				s.Balances = append(s.Balances, cfg.MinActivationBalance)
				if i < firstRegistered {
					continue
				}
				pqData := make([]byte, fieldparams.ValidatorPQDataLength)
				pqData[0] = 1
				binary.LittleEndian.PutUint64(pqData[8:], uint64(i))
				// The legacy key is the BLS key prefix, a registered key must differ from it.
				pqData[16] = 1
				s.ValidatorPqRegistrations = append(s.ValidatorPqRegistrations, &ethpb.ValidatorPQRegistration{
					ValidatorIndex: i,
					TargetIndex:    i,
					PqData:         pqData,
					SweepThreshold: make([]byte, fieldparams.SweepThresholdLength),
				})
			}
			return nil
		})
		require.NoError(t, err)
		return st
	}

	first, err := gloas.UpgradeToPQ(ctx, preState(0xaa, 0))
	require.NoError(t, err)
	require.NoError(t, helpers.UpdateCommitteeCache(ctx, first, cfg.PQForkEpoch))
	active, err := helpers.ActiveValidatorIndices(ctx, first, cfg.PQForkEpoch)
	require.NoError(t, err)
	require.Equal(t, count, len(active))

	second, err := gloas.UpgradeToPQ(ctx, preState(0xbb, 1))
	require.NoError(t, err)

	set, err := second.AttestingSet(cfg.PQForkEpoch)
	require.NoError(t, err)
	want := slices.Concat(set.Core, set.Orbit)
	slices.Sort(want)
	require.Equal(t, count-1, len(want))
	require.Equal(t, false, slices.Contains(want, 0))

	active, err = helpers.ActiveValidatorIndices(ctx, second, cfg.PQForkEpoch)
	require.NoError(t, err)
	require.Equal(t, true, slices.Equal(want, active), "active indices differ from the attesting set")

	window, err := second.PTCWindow()
	require.NoError(t, err)
	for _, ptc := range window[cfg.SlotsPerEpoch:] {
		require.Equal(t, false, slices.Contains(ptc.ValidatorIndices, 0))
	}
}
