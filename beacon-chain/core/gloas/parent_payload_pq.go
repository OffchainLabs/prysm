package gloas

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/pkg/errors"
)

// Spec: process_parent_execution_payload
func processParentExecutionPayloadPQ(ctx context.Context, st state.BeaconState, reqs *enginev1.ExecutionRequestsPQ, isParentFull bool, parentBid interfaces.ROExecutionPayloadBid) error {
	if reqs == nil {
		reqs = &enginev1.ExecutionRequestsPQ{}
	}
	if !isParentFull {
		if !IsEmptyExecutionRequests(reqs.Gloas()) || len(reqs.ValidatorPqRegistrations) != 0 || len(reqs.BuilderPqRegistrations) != 0 {
			return errors.New("parent was empty but parent_execution_requests is non-empty")
		}
		return nil
	}
	root, err := reqs.HashTreeRoot()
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
	return ApplyParentExecutionPayload(ctx, st, reqs.Gloas())
}
