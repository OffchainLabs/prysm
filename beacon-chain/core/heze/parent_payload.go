package heze

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
)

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
