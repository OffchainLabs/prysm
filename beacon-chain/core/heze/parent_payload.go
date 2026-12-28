package heze

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

func ProcessParentExecutionPayload(ctx context.Context, st state.BeaconState, blk interfaces.ReadOnlyBeaconBlock) error {
	body := blk.Body()
	bid, err := body.ExecutionPayloadBid()
	if err != nil {
		return errors.Wrap(err, "could not get execution payload bid")
	}
	parentBid, err := st.LatestExecutionPayloadBid()
	if err != nil {
		return errors.Wrap(err, "could not get parent execution payload bid")
	}
	reqs, err := body.ParentExecutionRequestsHeze()
	if err != nil {
		return errors.Wrap(err, "could not get parent execution requests")
	}
	if reqs == nil {
		return errors.New("nil parent execution requests")
	}
	hasPQ := len(reqs.ValidatorPqRegistrations)+len(reqs.BuilderPqRegistrations) > 0

	if bid.ParentBlockHash() != parentBid.BlockHash() {
		if hasPQ || !gloas.IsEmptyExecutionRequests(reqs.Gloas()) {
			return errors.New("parent was empty but parent_execution_requests is non-empty")
		}
		return nil
	}

	var root [32]byte
	// A full parent from before the fork has a bid that commits to the Gloas requests type.
	if slots.ToEpoch(parentBid.Slot()) < params.BeaconConfig().HezeForkEpoch {
		if hasPQ {
			return errors.New("parent is from before the fork but parent_execution_requests has pq registrations")
		}
		root, err = reqs.Gloas().HashTreeRoot()
	} else {
		root, err = reqs.HashTreeRoot()
	}
	if err != nil {
		return errors.Wrap(err, "could not compute parent execution requests root")
	}
	if want := parentBid.ExecutionRequestsRoot(); root != want {
		return errors.Errorf("parent execution requests root mismatch: block=%#x, bid=%#x", root, want)
	}
	return ApplyParentExecutionPayload(ctx, st, reqs)
}

func ApplyParentExecutionPayload(ctx context.Context, st state.BeaconState, reqs *enginev1.ExecutionRequestsHeze) error {
	if reqs == nil {
		return errors.New("nil execution requests")
	}
	if err := ValidateExecutionRequestLengths(reqs); err != nil {
		return err
	}
	if err := gloas.ApplyParentExecutionPayload(ctx, st, reqs.Gloas()); err != nil {
		return err
	}
	if err := ProcessValidatorPQRegistrationRequests(st, reqs.ValidatorPqRegistrations); err != nil {
		return errors.Wrap(err, "could not process validator pq registration requests")
	}
	return errors.Wrap(ProcessBuilderPQRegistrationRequests(st, reqs.BuilderPqRegistrations), "could not process builder pq registration requests")
}

// A Heze state can sit on a Gloas parent envelope, so the requests type follows the state.
func ApplyParentEnvelope(ctx context.Context, st state.BeaconState, env *ethpb.BlindedExecutionPayloadEnvelope) error {
	if st.Version() < version.Heze {
		return gloas.ApplyParentExecutionPayload(ctx, st, env.GetExecutionRequests())
	}
	if reqs := env.GetExecutionRequestsHeze(); reqs != nil {
		return ApplyParentExecutionPayload(ctx, st, reqs)
	}
	return ApplyParentExecutionPayload(ctx, st, env.GetExecutionRequests().Heze())
}

func ValidateExecutionRequestLengths(reqs *enginev1.ExecutionRequestsHeze) error {
	cfg := params.BeaconConfig()
	if n := uint64(len(reqs.GetValidatorPqRegistrations())); n > cfg.MaxValidatorPQRegistrationRequestsPerPayload {
		return errors.Errorf("too many validator pq registration requests: %d > %d", n, cfg.MaxValidatorPQRegistrationRequestsPerPayload)
	}
	if n := uint64(len(reqs.GetBuilderPqRegistrations())); n > cfg.MaxBuilderPQRegistrationRequestsPerPayload {
		return errors.Errorf("too many builder pq registration requests: %d > %d", n, cfg.MaxBuilderPQRegistrationRequestsPerPayload)
	}
	return gloas.ValidateExecutionRequestLengths(reqs.Gloas())
}
