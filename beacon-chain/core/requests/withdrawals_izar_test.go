package requests_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/requests"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func izarRequestState(t *testing.T) state.BeaconState {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.ShardCommitteePeriod = 0
	cfg.ConsolidationChurnLimitQuotient = 1
	params.OverrideBeaconConfig(cfg)

	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(4, cfg.MinActivationBalance), func(s *eth.BeaconStateIzar) error {
		for i, v := range s.Validators {
			v.PublicKey = bytesutil.PadTo([]byte{byte(i + 1)}, fieldparams.XMSSPubkeyLength)
			s.AttestingSets[0].Core = append(s.AttestingSets[0].Core, primitives.ValidatorIndex(i))
		}
		return nil
	})
	require.NoError(t, err)
	return st
}

func TestProcessWithdrawalRequests_Izar_ZeroExecutionAddress(t *testing.T) {
	st := izarRequestState(t)
	pubkey := st.PubkeyAtIndex(0)
	st, err := requests.ProcessWithdrawalRequests(t.Context(), st, []*enginev1.WithdrawalRequest{{
		SourceAddress:   make([]byte, fieldparams.FeeRecipientLength),
		ValidatorPubkey: pubkey[:],
		Amount:          params.BeaconConfig().FullExitRequestAmount,
	}})
	require.NoError(t, err)

	val, err := st.ValidatorAtIndexReadOnly(0)
	require.NoError(t, err)
	require.NotEqual(t, params.BeaconConfig().FarFutureEpoch, val.ExitEpoch())
}
