package gloas

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/pkg/errors"
)

// Spec: process_parent_execution_payload
func processParentExecutionPayloadPQ(ctx context.Context, st state.BeaconState, reqs *enginev1.ExecutionRequestsPQ, isParentFull bool, bidRequestsRoot [32]byte) error {
	if reqs == nil {
		reqs = &enginev1.ExecutionRequestsPQ{}
	}
	if !isParentFull {
		if !IsEmptyExecutionRequests(reqs.Gloas()) || len(reqs.ValidatorPqRegistrations) != 0 || len(reqs.BuilderPqRegistrations) != 0 ||
			len(reqs.ValidatorPreregistrations) != 0 || len(reqs.BuilderPreregistrations) != 0 || len(reqs.VoluntaryExits) != 0 {
			return errors.New("parent was empty but parent_execution_requests is non-empty")
		}
		return nil
	}
	root, err := reqs.HashTreeRoot()
	if err != nil {
		return errors.Wrap(err, "could not compute parent execution requests root")
	}
	if root != bidRequestsRoot {
		return errors.Errorf("parent execution requests root mismatch: block=%#x, bid=%#x", root, bidRequestsRoot)
	}
	return ApplyParentExecutionPayloadPQ(ctx, st, reqs)
}

// Spec: apply_parent_execution_payload
func ApplyParentExecutionPayloadPQ(ctx context.Context, st state.BeaconState, reqs *enginev1.ExecutionRequestsPQ) error {
	if err := ApplyParentExecutionPayload(ctx, st, reqs.Gloas()); err != nil {
		return err
	}
	if err := processValidatorPreregistrationRequests(st, reqs.ValidatorPreregistrations); err != nil {
		return errors.Wrap(err, "could not process validator preregistration requests")
	}
	if err := processBuilderPreregistrationRequests(st, reqs.BuilderPreregistrations); err != nil {
		return errors.Wrap(err, "could not process builder preregistration requests")
	}
	return errors.Wrap(processVoluntaryExitRequests(ctx, st, reqs.VoluntaryExits), "could not process voluntary exit requests")
}
