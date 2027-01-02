package gloas

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/pkg/errors"
)

// Spec: process_builder_deposit_request
func ProcessBuilderDepositRequestsIzar(st state.BeaconState, requests []*enginev1.BuilderDepositRequestIzar) error {
	for _, request := range requests {
		if request == nil {
			return errors.New("nil builder deposit request")
		}
		pubkey := stateutil.PadXMSSPubkey(request.Pubkey)
		if idx, isBuilder := st.BuilderIndexByPubkey(pubkey); isBuilder {
			if err := topUpBuilder(st, idx, request.Amount); err != nil {
				return errors.Wrap(err, "could not top up builder")
			}
			continue
		}
		// AddBuilderFromDeposit reads only the execution address out of the credentials.
		var credentials [fieldparams.RootLength]byte
		copy(credentials[12:], request.ExecutionAddress)
		if err := st.AddBuilderFromDeposit(pubkey, credentials, request.Amount); err != nil {
			return errors.Wrap(err, "could not add builder")
		}
		builderDepositsProcessedTotal.Inc()
	}
	return nil
}
