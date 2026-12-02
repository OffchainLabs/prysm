package client

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	validatorpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/validator-client"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// signExecutionPayloadEnvelope signs the execution payload envelope using the
// proposer's key. The envelope is signed with DomainBeaconBuilder since it is
// a builder artifact — even in the self-build case where the proposer acts as
// their own builder.
func (v *validator) signExecutionPayloadEnvelope(
	ctx context.Context,
	pubKey [fieldparams.BLSPubkeyLength]byte,
	slot primitives.Slot,
	envelope *ethpb.ExecutionPayloadEnvelope,
) (*ethpb.SignedExecutionPayloadEnvelope, error) {
	sig, err := v.signEnvelope(ctx, pubKey, slot, envelope, &validatorpb.SignRequest{
		Object: &validatorpb.SignRequest_ExecutionPayloadEnvelope{
			ExecutionPayloadEnvelope: envelope,
		},
	})
	if err != nil {
		return nil, err
	}
	return &ethpb.SignedExecutionPayloadEnvelope{
		Message:   envelope,
		Signature: sig,
	}, nil
}

// signEnvelope fills req with the signing root of envelope under DomainBeaconBuilder and signs it.
func (v *validator) signEnvelope(
	ctx context.Context,
	pubKey [fieldparams.BLSPubkeyLength]byte,
	slot primitives.Slot,
	envelope ssz.HashRoot,
	req *validatorpb.SignRequest,
) ([]byte, error) {
	ctx, span := trace.StartSpan(ctx, "validator.signExecutionPayloadEnvelope")
	defer span.End()

	epoch := slots.ToEpoch(slot)

	domain, err := v.domainData(ctx, epoch, params.BeaconConfig().DomainBeaconBuilder[:])
	if err != nil {
		return nil, errors.Wrap(err, "could not get domain data")
	}
	if domain == nil {
		return nil, errors.New("nil domain data")
	}

	signingRoot, err := signing.ComputeSigningRoot(envelope, domain.SignatureDomain)
	if err != nil {
		return nil, errors.Wrap(err, "could not compute signing root")
	}

	req.PublicKey = pubKey[:]
	req.SigningRoot = signingRoot[:]
	req.SignatureDomain = domain.SignatureDomain
	req.SigningSlot = slot
	sig, err := v.km.Sign(ctx, req)
	if err != nil {
		return nil, errors.Wrap(err, "could not sign execution payload envelope")
	}
	return sig.Marshal(), nil
}

func (v *validator) proposeSelfBuildEnvelope(
	ctx context.Context,
	slot primitives.Slot,
	pubKey [fieldparams.BLSPubkeyLength]byte,
	blk interfaces.SignedBeaconBlock,
) error {
	if blk.Version() < version.Gloas {
		return nil
	}

	bid, err := blk.Block().Body().ExecutionPayloadBid()
	if err != nil {
		return fmt.Errorf("no execution payload bid found in block body, %w", err)
	}
	if bid.BuilderIndex() != params.BeaconConfig().BuilderIndexSelfBuild {
		// only used for self build
		return nil
	}

	blockRoot, err := blk.Block().HashTreeRoot()
	if err != nil {
		return errors.Wrap(err, "could not compute beacon block root")
	}

	if blk.Version() >= version.Heze {
		if err := v.publishSelfBuildEnvelopeHeze(ctx, slot, pubKey, blockRoot); err != nil {
			validatorSelfBuildEnvelopeSubmissionTotal.WithLabelValues("failed").Inc()
			return err
		}
		validatorSelfBuildEnvelopeSubmissionTotal.WithLabelValues("success").Inc()
		return nil
	}

	envelope, err := v.validatorClient.GetExecutionPayloadEnvelope(ctx, slot, blockRoot)
	if err != nil {
		validatorSelfBuildEnvelopeSubmissionTotal.WithLabelValues("failed").Inc()
		return errors.Wrap(err, "failed to get execution payload envelope for self-build")
	}

	signedEnvelope, err := v.signExecutionPayloadEnvelope(ctx, pubKey, slot, envelope)
	if err != nil {
		validatorSelfBuildEnvelopeSubmissionTotal.WithLabelValues("failed").Inc()
		return errors.Wrap(err, "could not sign execution payload envelope")
	}

	if _, err := v.validatorClient.PublishExecutionPayloadEnvelope(ctx, signedEnvelope); err != nil {
		validatorSelfBuildEnvelopeSubmissionTotal.WithLabelValues("failed").Inc()
		return errors.Wrap(err, "failed to publish execution payload envelope")
	}
	validatorSelfBuildEnvelopeSubmissionTotal.WithLabelValues("success").Inc()

	return nil
}
