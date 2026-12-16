package validator

import (
	"context"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/core"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// GetAttesterDuties returns attester duties for the requested validators at the given epoch.
func (vs *Server) GetAttesterDuties(ctx context.Context, req *ethpb.AttesterDutiesRequest) (*ethpb.AttesterDutiesResponse, error) {
	ctx, span := trace.StartSpan(ctx, "validator.GetAttesterDuties")
	defer span.End()

	if vs.SyncChecker.Syncing() {
		return nil, status.Error(codes.Unavailable, "Syncing to latest head, not ready to respond")
	}

	currentEpoch := slots.ToEpoch(vs.TimeFetcher.CurrentSlot())
	if req.Epoch > currentEpoch+1 {
		return nil, status.Errorf(codes.InvalidArgument, "Request epoch %d can not be greater than next epoch %d", req.Epoch, currentEpoch+1)
	}

	stateEpoch := req.Epoch
	if req.Epoch == currentEpoch+1 {
		stateEpoch = currentEpoch
	}
	s, err := vs.stateForEpoch(ctx, stateEpoch)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get state for epoch: %v", err)
	}

	duties, rpcErr := vs.CoreService.AttesterDuties(ctx, s, req.Epoch, req.ValidatorIndices)
	if rpcErr != nil {
		return nil, status.Errorf(core.ErrorReasonToGRPC(rpcErr.Reason), "%v", rpcErr.Err)
	}

	dependentRoot, err := vs.attestationDependentRoot(ctx, s, req.Epoch)
	if err != nil {
		return nil, err
	}

	optimistic, err := vs.OptimisticModeFetcher.IsOptimistic(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not determine optimistic status: %v", err)
	}

	dutiesResponses := make([]*ethpb.AttesterDuty, len(duties))
	for i, d := range duties {
		dutiesResponses[i] = &ethpb.AttesterDuty{
			Pubkey:                  d.Pubkey[:],
			ValidatorIndex:          d.ValidatorIndex,
			CommitteeIndex:          d.CommitteeIndex,
			CommitteeLength:         d.CommitteeLength,
			CommitteesAtSlot:        d.CommitteesAtSlot,
			ValidatorCommitteeIndex: d.ValidatorCommitteeIndex,
			Slot:                    d.Slot,
		}
	}

	return &ethpb.AttesterDutiesResponse{
		DependentRoot:       dependentRoot,
		ExecutionOptimistic: optimistic,
		Duties:              dutiesResponses,
	}, nil
}

// GetProposerDutiesV2 returns proposer duties for the given epoch.
func (vs *Server) GetProposerDutiesV2(ctx context.Context, req *ethpb.ProposerDutiesRequest) (*ethpb.ProposerDutiesResponse, error) {
	ctx, span := trace.StartSpan(ctx, "validator.GetProposerDutiesV2")
	defer span.End()

	if vs.SyncChecker.Syncing() {
		return nil, status.Error(codes.Unavailable, "Syncing to latest head, not ready to respond")
	}

	currentEpoch := slots.ToEpoch(vs.TimeFetcher.CurrentSlot())
	if req.Epoch > currentEpoch+1 {
		return nil, status.Errorf(codes.InvalidArgument, "Request epoch %d can not be greater than next epoch %d", req.Epoch, currentEpoch+1)
	}

	stateEpoch := req.Epoch
	if req.Epoch == currentEpoch+1 && currentEpoch >= params.BeaconConfig().FuluForkEpoch {
		stateEpoch = currentEpoch
	}
	s, err := vs.stateForEpoch(ctx, stateEpoch)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get state for epoch: %v", err)
	}

	duties, rpcErr := vs.CoreService.ProposerDuties(ctx, s, req.Epoch)
	if rpcErr != nil {
		return nil, status.Errorf(core.ErrorReasonToGRPC(rpcErr.Reason), "%v", rpcErr.Err)
	}

	dependentRoot, err := vs.proposalDependentRoot(ctx, s, req.Epoch)
	if err != nil {
		return nil, err
	}

	optimistic, err := vs.OptimisticModeFetcher.IsOptimistic(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not determine optimistic status: %v", err)
	}

	dutiesResponses := make([]*ethpb.ProposerDutyV2, len(duties))
	for i, d := range duties {
		dutiesResponses[i] = &ethpb.ProposerDutyV2{
			Pubkey:         d.Pubkey[:],
			ValidatorIndex: d.ValidatorIndex,
			Slot:           d.Slot,
		}
	}

	return &ethpb.ProposerDutiesResponse{
		DependentRoot:       dependentRoot,
		ExecutionOptimistic: optimistic,
		Duties:              dutiesResponses,
	}, nil
}

// GetSyncCommitteeDuties returns sync committee duties for the requested validators at the given epoch.
func (vs *Server) GetSyncCommitteeDuties(ctx context.Context, req *ethpb.SyncCommitteeDutiesRequest) (*ethpb.SyncCommitteeDutiesResponse, error) {
	ctx, span := trace.StartSpan(ctx, "validator.GetSyncCommitteeDuties")
	defer span.End()

	if vs.SyncChecker.Syncing() {
		return nil, status.Error(codes.Unavailable, "Syncing to latest head, not ready to respond")
	}

	currentEpoch := slots.ToEpoch(vs.TimeFetcher.CurrentSlot())
	lastValidEpoch := core.SyncCommitteeDutiesLastValidEpoch(currentEpoch)
	if req.Epoch > lastValidEpoch {
		return nil, status.Errorf(codes.InvalidArgument, "Request epoch %d can not be greater than last valid epoch %d for sync committee duties", req.Epoch, lastValidEpoch)
	}

	stateEpoch := req.Epoch
	if req.Epoch > currentEpoch {
		stateEpoch = currentEpoch
	}
	s, err := vs.stateForEpoch(ctx, stateEpoch)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get state for epoch: %v", err)
	}

	duties, rpcErr := vs.CoreService.SyncCommitteeDuties(ctx, s, req.Epoch, req.ValidatorIndices)
	if rpcErr != nil {
		return nil, status.Errorf(core.ErrorReasonToGRPC(rpcErr.Reason), "%v", rpcErr.Err)
	}

	optimistic, err := vs.OptimisticModeFetcher.IsOptimistic(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not determine optimistic status: %v", err)
	}

	dutiesResponses := make([]*ethpb.SyncCommitteeDuty, len(duties))
	for i, d := range duties {
		dutiesResponses[i] = &ethpb.SyncCommitteeDuty{
			Pubkey:                        d.Pubkey[:],
			ValidatorIndex:                d.ValidatorIndex,
			ValidatorSyncCommitteeIndices: d.ValidatorSyncCommitteeIndices,
		}
	}

	return &ethpb.SyncCommitteeDutiesResponse{
		ExecutionOptimistic: optimistic,
		Duties:              dutiesResponses,
	}, nil
}

// GetPTCDuties returns payload timeliness committee duties for the requested validators at the given epoch.
func (vs *Server) GetPTCDuties(ctx context.Context, req *ethpb.PTCDutiesRequest) (*ethpb.PTCDutiesResponse, error) {
	ctx, span := trace.StartSpan(ctx, "validator.GetPTCDuties")
	defer span.End()

	if vs.SyncChecker.Syncing() {
		return nil, status.Error(codes.Unavailable, "Syncing to latest head, not ready to respond")
	}

	if req.Epoch < params.BeaconConfig().GloasForkEpoch {
		return nil, status.Errorf(codes.InvalidArgument, "Request epoch %d is before Gloas fork epoch %d", req.Epoch, params.BeaconConfig().GloasForkEpoch)
	}

	currentEpoch := slots.ToEpoch(vs.TimeFetcher.CurrentSlot())
	nextEpoch := currentEpoch.Add(1)
	if req.Epoch > nextEpoch {
		return nil, status.Errorf(codes.InvalidArgument, "Request epoch %d can not be greater than next epoch %d", req.Epoch, nextEpoch)
	}

	if req.Epoch == params.BeaconConfig().GloasForkEpoch && currentEpoch < req.Epoch {
		forkStart, err := slots.StartTime(vs.TimeFetcher.GenesisTime(), slots.UnsafeEpochStart(req.Epoch))
		if err != nil || time.Until(forkStart) > params.BeaconConfig().MaximumGossipClockDisparityDuration() {
			return nil, status.Errorf(codes.InvalidArgument, "PTC duties for the Gloas fork epoch %d are not available until the fork", req.Epoch)
		}
	}

	// The fork epoch PTC comes from initialize_ptc_window, which needs the post-upgrade state.
	stateEpoch := req.Epoch
	if req.Epoch == currentEpoch+1 && req.Epoch != params.BeaconConfig().GloasForkEpoch {
		stateEpoch = currentEpoch
	}
	s, err := vs.stateForEpoch(ctx, stateEpoch)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get state for epoch: %v", err)
	}

	duties, rpcErr := vs.CoreService.PTCDuties(ctx, s, req.Epoch, req.ValidatorIndices)
	if rpcErr != nil {
		return nil, status.Errorf(core.ErrorReasonToGRPC(rpcErr.Reason), "%v", rpcErr.Err)
	}

	dependentRoot, err := core.PTCDependentRoot(s, req.Epoch)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get dependent root: %v", err)
	}
	if dependentRoot == nil {
		r, err := vs.BeaconDB.GenesisBlockRoot(ctx)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Could not get genesis block root: %v", err)
		}
		dependentRoot = r[:]
	}

	optimistic, err := vs.OptimisticModeFetcher.IsOptimistic(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not determine optimistic status: %v", err)
	}

	dutiesResponses := make([]*ethpb.PTCDuty, len(duties))
	for i, d := range duties {
		dutiesResponses[i] = &ethpb.PTCDuty{
			Pubkey:         d.Pubkey[:],
			ValidatorIndex: d.ValidatorIndex,
			Slot:           d.Slot,
		}
	}

	return &ethpb.PTCDutiesResponse{
		DependentRoot:       dependentRoot,
		ExecutionOptimistic: optimistic,
		Duties:              dutiesResponses,
	}, nil
}

// attestationDependentRoot returns the dependent root for attestation-style duties.
// For epochs <= 1 it returns the genesis block root; otherwise it computes the root from state.
func (vs *Server) attestationDependentRoot(ctx context.Context, s state.ReadOnlyBeaconState, epoch primitives.Epoch) ([]byte, error) {
	if epoch <= 1 {
		r, err := vs.BeaconDB.GenesisBlockRoot(ctx)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Could not get genesis block root: %v", err)
		}
		return r[:], nil
	}
	root, err := core.AttestationDependentRoot(s, epoch)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get dependent root: %v", err)
	}
	return root, nil
}

// proposalDependentRoot returns the dependent root for proposer duties.
// Epoch 0 always needs genesis root. Epoch 1 also needs it post-Fulu because
// V2 uses AttestationDependentRoot which requires epoch > 1.
func (vs *Server) proposalDependentRoot(ctx context.Context, s state.ReadOnlyBeaconState, epoch primitives.Epoch) ([]byte, error) {
	if epoch == 0 || (epoch == 1 && s.Version() >= version.Fulu) {
		r, err := vs.BeaconDB.GenesisBlockRoot(ctx)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Could not get genesis block root: %v", err)
		}
		return r[:], nil
	}
	root, err := core.ProposalDependentRootV2(s, epoch)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get dependent root: %v", err)
	}
	return root, nil
}
