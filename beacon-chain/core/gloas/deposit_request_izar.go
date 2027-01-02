package gloas

import (
	"bytes"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/pkg/errors"
)

// Spec: queue_legacy_deposit_refund
func legacyDepositRefund(credentials []byte, amount uint64) *ethpb.BuilderPendingWithdrawal {
	cfg := params.BeaconConfig()
	switch credentials[0] {
	case cfg.ETH1AddressWithdrawalPrefixByte, cfg.CompoundingWithdrawalPrefixByte, cfg.BuilderWithdrawalPrefixByte:
		return &ethpb.BuilderPendingWithdrawal{
			BuilderIndex: primitives.BuilderIndexDepositRefund,
			FeeRecipient: bytes.Clone(credentials[12:]),
			Amount:       primitives.Gwei(amount),
		}
	}
	return nil
}

func queueLegacyDepositRefund(st state.BeaconState, credentials []byte, amount uint64) error {
	if len(credentials) != fieldparams.RootLength {
		return errors.Errorf("invalid withdrawal credentials length %d", len(credentials))
	}
	refund := legacyDepositRefund(credentials, amount)
	if refund == nil {
		return nil
	}
	return st.AppendBuilderPendingWithdrawals([]*ethpb.BuilderPendingWithdrawal{refund})
}

// Spec: process_validator_deposit_request
func processValidatorDepositRequests(st state.BeaconState, requests []*enginev1.ValidatorDepositRequest) error {
	for _, request := range requests {
		if request == nil {
			return errors.New("nil validator deposit request")
		}
		if err := st.AppendPendingValidatorDeposit(&ethpb.PendingValidatorDeposit{
			Pubkey:              request.Pubkey,
			VrfRoot:             request.VrfRoot,
			ExecutionAddress:    request.ExecutionAddress,
			MaxEffectiveBalance: request.MaxEffectiveBalance,
			Amount:              request.Amount,
			Slot:                st.Slot(),
		}); err != nil {
			return errors.Wrap(err, "could not append pending validator deposit")
		}
	}
	return nil
}
