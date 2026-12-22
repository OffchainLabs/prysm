package gloas

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/pkg/errors"
)

// Spec: process_deposit_request
func processDepositRequestsPQ(st state.BeaconState, requests []*enginev1.DepositRequest) error {
	for _, request := range requests {
		if request == nil {
			return errors.New("nil deposit request")
		}
		// A request that names a BLS public key is ignored and its amount is not credited.
		if helpers.IsLegacyPubkey(request.Pubkey) {
			continue
		}
		if err := st.AppendPendingDeposit(&ethpb.PendingDeposit{
			PublicKey:             request.Pubkey,
			WithdrawalCredentials: request.WithdrawalCredentials,
			Amount:                request.Amount,
			Signature:             request.Signature,
			Slot:                  st.Slot(),
		}); err != nil {
			return errors.Wrap(err, "could not append deposit request")
		}
	}
	return nil
}
