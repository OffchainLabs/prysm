package client

import (
	"context"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	validatorpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/validator-client"
	"github.com/pkg/errors"
)

// signExecutionPayloadEnvelopeHeze signs the Heze execution payload envelope, which commits to the omission claims.
func (v *validator) signExecutionPayloadEnvelopeHeze(
	ctx context.Context,
	pubKey [fieldparams.BLSPubkeyLength]byte,
	slot primitives.Slot,
	envelope *ethpb.ExecutionPayloadEnvelopeHeze,
) (*ethpb.SignedExecutionPayloadEnvelopeHeze, error) {
	// The remote signer API has no Heze envelope type yet, so the request carries only the signing root.
	sig, err := v.signEnvelope(ctx, pubKey, slot, envelope, &validatorpb.SignRequest{})
	if err != nil {
		return nil, err
	}
	return &ethpb.SignedExecutionPayloadEnvelopeHeze{
		Message:   envelope,
		Signature: sig,
	}, nil
}

// publishSelfBuildEnvelopeHeze gets, signs and publishes the Heze self-build envelope, which carries the omission claims.
func (v *validator) publishSelfBuildEnvelopeHeze(
	ctx context.Context,
	slot primitives.Slot,
	pubKey [fieldparams.BLSPubkeyLength]byte,
	blockRoot [32]byte,
) error {
	envelope, err := v.validatorClient.GetExecutionPayloadEnvelopeHeze(ctx, slot, blockRoot)
	if err != nil {
		return errors.Wrap(err, "failed to get execution payload envelope for self-build")
	}
	signed, err := v.signExecutionPayloadEnvelopeHeze(ctx, pubKey, slot, envelope)
	if err != nil {
		return errors.Wrap(err, "could not sign execution payload envelope")
	}
	if _, err := v.validatorClient.PublishExecutionPayloadEnvelopeHeze(ctx, signed); err != nil {
		return errors.Wrap(err, "failed to publish execution payload envelope")
	}
	return nil
}
