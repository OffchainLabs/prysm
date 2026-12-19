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
		if !IsEmptyExecutionRequests(reqs.Gloas()) || len(reqs.ValidatorPqRegistrations) != 0 || len(reqs.BuilderPqRegistrations) != 0 ||
			len(reqs.ValidatorPreregistrations) != 0 || len(reqs.BuilderPreregistrations) != 0 || len(reqs.VoluntaryExits) != 0 ||
			len(reqs.SweepThresholds) != 0 {
			return errors.New("parent was empty but parent_execution_requests is non-empty")
		}
		return nil
	}
	var hashed interface{ HashTreeRoot() ([32]byte, error) } = reqs
	// Spec: compute_pre_fork_execution_requests_root, a bid from before the fork commits to the Heze type
	if slots.ToEpoch(parentBid.Slot()) < params.BeaconConfig().PQForkEpoch {
		if len(reqs.ValidatorPreregistrations) != 0 || len(reqs.BuilderPreregistrations) != 0 || len(reqs.VoluntaryExits) != 0 ||
			len(reqs.SweepThresholds) != 0 {
			return errors.New("parent from before the fork carries post-fork execution requests")
		}
		hashed = reqs.Heze()
	}
	root, err := hashed.HashTreeRoot()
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
	if err := ApplyParentExecutionPayload(ctx, st, reqs.Gloas()); err != nil {
		return err
	}
	if err := processValidatorPreregistrationRequests(st, reqs.ValidatorPreregistrations); err != nil {
		return errors.Wrap(err, "could not process validator preregistration requests")
	}
	if err := processBuilderPreregistrationRequests(st, reqs.BuilderPreregistrations); err != nil {
		return errors.Wrap(err, "could not process builder preregistration requests")
	}
	if err := processVoluntaryExitRequests(ctx, st, reqs.VoluntaryExits); err != nil {
		return errors.Wrap(err, "could not process voluntary exit requests")
	}
	return errors.Wrap(processSetSweepThresholdRequests(st, reqs.SweepThresholds), "could not process sweep threshold requests")
}
