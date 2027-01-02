package transition_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestProcessEpoch_Izar(t *testing.T) {
	helpers.ClearCache()
	const validators = 64
	cfg := params.BeaconConfig()
	// Forks before Izar rotate the sync committees at the end of this epoch.
	epoch := cfg.EpochsPerSyncCommitteePeriod - 1
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(validators, cfg.MinActivationBalance), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = cfg.SlotsPerEpoch.Mul(uint64(epoch)+1) - 1
		core := make([]primitives.ValidatorIndex, validators)
		for i := range core {
			core[i] = primitives.ValidatorIndex(i)
		}
		for _, e := range []primitives.Epoch{epoch - 1, epoch, epoch + 1} {
			s.AttestingSets[e%fieldparams.AttestingSetEpochs] = &ethpb.AttestingSet{Epoch: e, Core: core}
		}
		s.PendingValidatorDeposits = []*ethpb.PendingValidatorDeposit{{
			Pubkey:              bytesutil.PadTo([]byte{1}, fieldparams.XMSSPubkeyLength),
			VrfRoot:             make([]byte, fieldparams.VRFNodeLength),
			ExecutionAddress:    make([]byte, fieldparams.FeeRecipientLength),
			MaxEffectiveBalance: cfg.MinActivationBalance,
			Amount:              cfg.MinActivationBalance,
		}}
		return nil
	})
	require.NoError(t, err)

	st, err = transition.ProcessEpoch(t.Context(), st)
	require.NoError(t, err)

	require.Equal(t, validators+1, st.NumValidators())
	deposits, err := st.PendingValidatorDeposits()
	require.NoError(t, err)
	require.Equal(t, 0, len(deposits))
	set, err := st.AttestingSet(epoch + 2)
	require.NoError(t, err)
	require.Equal(t, validators, len(set.Core))
}
