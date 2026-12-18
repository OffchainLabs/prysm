package gloas

import (
	"bytes"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/pkg/errors"
)

// Spec: process_deposit_request
func processDepositRequestsPQ(st state.BeaconState, requests []*enginev1.DepositRequest) error {
	preregistrations, err := st.ValidatorPreregistrations()
	if err != nil {
		return errors.Wrap(err, "could not get validator preregistrations")
	}
	byPubkey := preregistrationsByPubkey(preregistrations)
	for _, request := range requests {
		if request == nil {
			return errors.New("nil deposit request")
		}
		// A request that names a BLS public key is ignored and its amount is not credited.
		if helpers.IsLegacyPubkey(request.Pubkey) {
			continue
		}
		key := toXMSSPubkey(request.Pubkey[stateutil.XMSSPubkeyPrefixLength:])
		if p, ok := byPubkey[key]; ok {
			if !bytes.Equal(request.WithdrawalCredentials, p.WithdrawalCredentials) {
				continue
			}
			if len(request.Signature) < fieldparams.VRFNodeLength || !bytes.Equal(request.Signature[:fieldparams.VRFNodeLength], p.VrfRoot) {
				continue
			}
			delete(byPubkey, key)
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
	if len(byPubkey) == len(preregistrations) {
		return nil
	}
	return st.SetValidatorPreregistrations(remainingPreregistrations(preregistrations, byPubkey))
}
