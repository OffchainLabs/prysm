package gloas

import (
	"bytes"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	"github.com/OffchainLabs/prysm/v7/config/params"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/pkg/errors"
)

// Spec: process_set_sweep_threshold_request
func processSetSweepThresholdRequests(st state.BeaconState, requests []*enginev1.SetSweepThresholdRequest) error {
	cfg := params.BeaconConfig()
	for _, request := range requests {
		if request == nil {
			continue
		}
		index, ok := st.ValidatorIndexByPubkey(stateutil.PadXMSSPubkey(request.ValidatorPubkey))
		if !ok {
			continue
		}
		val, err := st.ValidatorAtIndexReadOnly(index)
		if err != nil {
			return errors.Wrap(err, "could not get validator")
		}
		if !bytes.Equal(val.GetWithdrawalCredentials()[12:], request.SourceAddress) {
			continue
		}
		if val.ExitEpoch() != cfg.FarFutureEpoch || val.MaxEffectiveBalance() == request.Threshold {
			continue
		}
		balance, err := st.BalanceAtIndex(index)
		if err != nil {
			return errors.Wrap(err, "could not get balance")
		}
		if request.Threshold < balance || request.Threshold%cfg.EffectiveBalanceIncrement != 0 {
			continue
		}
		if request.Threshold < cfg.MinActivationBalance || request.Threshold > cfg.MaxEffectiveBalanceIzar {
			continue
		}
		if err := st.SetMaxEffectiveBalanceAtIndex(index, request.Threshold); err != nil {
			return errors.Wrap(err, "could not set sweep threshold")
		}
	}
	return nil
}
