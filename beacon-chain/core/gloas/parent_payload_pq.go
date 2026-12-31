package gloas

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: process_parent_execution_payload
func processParentExecutionPayloadPQ(ctx context.Context, st state.BeaconState, reqs *enginev1.ExecutionRequestsPQ, isParentFull bool, parentBid interfaces.ROExecutionPayloadBid) error {
	if reqs == nil {
		reqs = &enginev1.ExecutionRequestsPQ{}
	}
	if !isParentFull {
		if !reqs.IsEmpty() {
			return errors.New("parent was empty but parent_execution_requests is non-empty")
		}
		return nil
	}
	var root [32]byte
	var err error
	// A parent payload from before the fork committed to the Heze requests type.
	if slots.ToEpoch(parentBid.Slot()) < params.BeaconConfig().PQForkEpoch {
		if len(reqs.ValidatorDeposits) != 0 || len(reqs.BuilderDeposits) != 0 {
			return errors.New("parent payload from before Izar carries Izar deposit requests")
		}
		root, err = reqs.Heze().HashTreeRoot()
	} else {
		root, err = reqs.HashTreeRoot()
	}
	if err != nil {
		return errors.Wrap(err, "could not compute parent execution requests root")
	}
	if bidRoot := parentBid.ExecutionRequestsRoot(); root != bidRoot {
		return errors.Errorf("parent execution requests root mismatch: block=%#x, bid=%#x", root, bidRoot)
	}
	return ApplyParentExecutionPayloadPQ(ctx, st, reqs)
}

// Spec: apply_parent_execution_payload
func ApplyParentExecutionPayloadPQ(ctx context.Context, st state.BeaconState, reqs *enginev1.ExecutionRequestsPQ) error {
	if reqs == nil {
		reqs = &enginev1.ExecutionRequestsPQ{}
	}
	cfg := params.BeaconConfig()
	if uint64(len(reqs.ValidatorDeposits)) > cfg.MaxValidatorDepositRequestsPerPayload {
		return errors.Errorf("too many validator deposit requests: %d > %d", len(reqs.ValidatorDeposits), cfg.MaxValidatorDepositRequestsPerPayload)
	}
	if uint64(len(reqs.BuilderDeposits)) > cfg.MaxBuilderDepositRequestsPerPayload {
		return errors.Errorf("too many builder deposit requests: %d > %d", len(reqs.BuilderDeposits), cfg.MaxBuilderDepositRequestsPerPayload)
	}
	if err := ApplyParentExecutionPayload(ctx, st, reqs.Gloas()); err != nil {
		return err
	}
	// The spec applies these before the availability and block hash updates, neither reads the other.
	if err := processValidatorDepositRequestsPQ(st, reqs.ValidatorDeposits); err != nil {
		return errors.Wrap(err, "could not process validator deposit requests")
	}
	return processBuilderDepositRequestsPQ(ctx, st, reqs.BuilderDeposits)
}
