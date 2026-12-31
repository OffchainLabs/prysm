package gloas

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	"github.com/OffchainLabs/prysm/v7/config/params"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/pkg/errors"
)

func refundLegacyBuilderDepositRequestsPQ(st state.BeaconState, requests []*enginev1.BuilderDepositRequest) error {
	for _, request := range requests {
		if request == nil {
			return errors.New("nil builder deposit request")
		}
		if err := queueLegacyDepositRefund(st, request.WithdrawalCredentials, request.Amount); err != nil {
			return errors.Wrap(err, "could not queue legacy builder deposit refund")
		}
	}
	return nil
}

// Spec: process_builder_deposit_request
func processBuilderDepositRequestsPQ(ctx context.Context, st state.BeaconState, requests []*enginev1.BuilderDepositRequestPQ) error {
	for _, request := range requests {
		if request == nil {
			return errors.New("nil builder deposit request")
		}
		pubkey := stateutil.PadXMSSPubkey(request.Pubkey)
		credentials := make([]byte, 32)
		credentials[0] = params.BeaconConfig().BuilderWithdrawalPrefixByte
		copy(credentials[12:], request.ExecutionAddress)
		// The shared code takes the padded key and credentials form, the request carries no signature to check.
		padded := &enginev1.BuilderDepositRequest{Pubkey: pubkey[:], WithdrawalCredentials: credentials, Amount: request.Amount}
		if err := processBuilderDepositRequest(ctx, st, padded, sigKnownValid); err != nil {
			return errors.Wrap(err, "could not process builder deposit request")
		}
	}
	return nil
}
