package gloas

import (
	"context"

	requests "github.com/OffchainLabs/prysm/v7/beacon-chain/core/requests"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: process_parent_execution_payload
func ProcessParentExecutionPayloadIzar(ctx context.Context, st state.BeaconState, blk interfaces.ReadOnlyBeaconBlock) error {
	body := blk.Body()
	bid, err := body.ExecutionPayloadBid()
	if err != nil {
		return errors.Wrap(err, "could not get execution payload bid")
	}
	parentBid, err := st.LatestExecutionPayloadBid()
	if err != nil {
		return errors.Wrap(err, "could not get parent execution payload bid")
	}
	reqs, err := body.ParentExecutionRequestsIzar()
	if err != nil {
		return errors.Wrap(err, "could not get parent execution requests")
	}
	if reqs == nil {
		return errors.New("nil parent execution requests")
	}

	if bid.ParentBlockHash() != parentBid.BlockHash() {
		if !isEmptyExecutionRequestsIzar(reqs) {
			return errors.New("parent was empty but parent_execution_requests is non-empty")
		}
		return nil
	}

	var root [32]byte
	// A full parent from before the fork committed to the Heze requests container.
	if slots.ToEpoch(parentBid.Slot()) < params.BeaconConfig().IzarForkEpoch {
		if len(reqs.ValidatorDeposits)+len(reqs.BuilderDeposits) > 0 {
			return errors.New("parent is from before the fork but parent_execution_requests has izar deposits")
		}
		root, err = reqs.Heze().HashTreeRoot()
	} else {
		root, err = reqs.HashTreeRoot()
	}
	if err != nil {
		return errors.Wrap(err, "could not compute parent execution requests root")
	}
	if want := parentBid.ExecutionRequestsRoot(); root != want {
		return errors.Errorf("parent execution requests root mismatch: block=%#x, bid=%#x", root, want)
	}
	return ApplyParentExecutionPayloadIzar(ctx, st, reqs)
}

// Spec: apply_parent_execution_payload
func ApplyParentExecutionPayloadIzar(ctx context.Context, st state.BeaconState, reqs *enginev1.ExecutionRequestsIzar) error {
	if reqs == nil {
		return errors.New("nil execution requests")
	}
	if err := validateExecutionRequestLengthsIzar(reqs); err != nil {
		return err
	}
	parentBid, err := st.LatestExecutionPayloadBid()
	if err != nil {
		return errors.Wrap(err, "could not get latest execution payload bid")
	}
	parentSlot := parentBid.Slot()

	if err := st.QueueBuilderPaymentForSlot(parentSlot); err != nil {
		return errors.Wrap(err, "could not queue builder payment")
	}

	for _, deposit := range reqs.Deposits {
		if deposit == nil {
			return errors.New("nil deposit request")
		}
		if err := queueLegacyDepositRefund(st, deposit.WithdrawalCredentials, deposit.Amount); err != nil {
			return errors.Wrap(err, "could not refund legacy deposit request")
		}
	}
	if _, err := requests.ProcessWithdrawalRequests(ctx, st, reqs.Withdrawals); err != nil {
		return errors.Wrap(err, "could not process withdrawal requests")
	}
	if err := requests.ProcessConsolidationRequests(ctx, st, reqs.Consolidations); err != nil {
		return errors.Wrap(err, "could not process consolidation requests")
	}
	for _, deposit := range reqs.LegacyBuilderDeposits {
		if deposit == nil {
			return errors.New("nil legacy builder deposit request")
		}
		if err := queueLegacyDepositRefund(st, deposit.WithdrawalCredentials, deposit.Amount); err != nil {
			return errors.Wrap(err, "could not refund legacy builder deposit request")
		}
	}
	if err := ProcessBuilderExitRequests(ctx, st, reqs.BuilderExits); err != nil {
		return err
	}
	if err := processValidatorDepositRequests(st, reqs.ValidatorDeposits); err != nil {
		return err
	}
	if err := ProcessBuilderDepositRequestsIzar(st, reqs.BuilderDeposits); err != nil {
		return errors.Wrap(err, "could not process builder deposit requests")
	}

	if err := st.SetExecutionPayloadAvailability(parentSlot, true); err != nil {
		return errors.Wrap(err, "could not set parent execution payload availability")
	}
	return errors.Wrap(st.SetLatestBlockHash(parentBid.BlockHash()), "could not set latest block hash")
}

func isEmptyExecutionRequestsIzar(r *enginev1.ExecutionRequestsIzar) bool {
	return len(r.Deposits)+len(r.Withdrawals)+len(r.Consolidations)+len(r.LegacyBuilderDeposits)+len(r.BuilderExits)+
		len(r.ValidatorPqRegistrations)+len(r.BuilderPqRegistrations)+len(r.ValidatorDeposits)+len(r.BuilderDeposits) == 0
}

func validateExecutionRequestLengthsIzar(reqs *enginev1.ExecutionRequestsIzar) error {
	cfg := params.BeaconConfig()
	for _, list := range []struct {
		name  string
		count int
		limit uint64
	}{
		{"withdrawal", len(reqs.Withdrawals), cfg.MaxWithdrawalRequestsPerPayload},
		{"consolidation", len(reqs.Consolidations), cfg.MaxConsolidationsRequestsPerPayload},
		{"legacy builder deposit", len(reqs.LegacyBuilderDeposits), cfg.MaxLegacyBuilderDepositRequestsPerPayload},
		{"builder exit", len(reqs.BuilderExits), cfg.MaxBuilderExitRequestsPerPayload},
		{"validator pq registration", len(reqs.ValidatorPqRegistrations), cfg.MaxValidatorPQRegistrationRequestsPerPayload},
		{"builder pq registration", len(reqs.BuilderPqRegistrations), cfg.MaxBuilderPQRegistrationRequestsPerPayload},
		{"validator deposit", len(reqs.ValidatorDeposits), cfg.MaxValidatorDepositRequestsPerPayload},
		{"builder deposit", len(reqs.BuilderDeposits), cfg.MaxBuilderDepositRequestsPerPayload},
	} {
		if uint64(list.count) > list.limit {
			return errors.Errorf("too many %s requests: %d > %d", list.name, list.count, list.limit)
		}
	}
	return nil
}
