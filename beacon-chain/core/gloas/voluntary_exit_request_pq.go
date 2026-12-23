package gloas

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/validators"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	"github.com/OffchainLabs/prysm/v7/config/params"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: process_voluntary_exit_request
func ProcessVoluntaryExitRequests(ctx context.Context, st state.BeaconState, requests []*enginev1.VoluntaryExitRequest) error {
	cfg := params.BeaconConfig()
	epoch := slots.ToEpoch(st.Slot())
	for _, request := range requests {
		if request == nil {
			continue
		}
		index, ok := st.ValidatorIndexByPubkey(stateutil.PadXMSSPubkey(request.Pubkey))
		if !ok {
			continue
		}
		val, err := st.ValidatorAtIndexReadOnly(index)
		if err != nil {
			return errors.Wrap(err, "could not get validator")
		}
		if !helpers.IsActiveValidatorUsingTrie(val, epoch) || val.ExitEpoch() != cfg.FarFutureEpoch {
			continue
		}
		if epoch < val.ActivationEpoch().AddEpoch(cfg.ShardCommitteePeriod) {
			continue
		}
		pending, err := st.PendingBalanceToWithdraw(index)
		if err != nil {
			return errors.Wrap(err, "could not get pending balance to withdraw")
		}
		if pending != 0 {
			continue
		}
		if _, err := validators.InitiateValidatorExit(ctx, st, index, nil); err != nil {
			return errors.Wrap(err, "could not initiate validator exit")
		}
	}
	return nil
}
