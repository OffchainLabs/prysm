package client

import (
	"bytes"
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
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
	envelope interfaces.ROExecutionPayloadEnvelope,
) (interfaces.ROSignedExecutionPayloadEnvelope, error) {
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

	signingRoot, err := signing.Data(envelope.HashTreeRoot, domain.SignatureDomain)
	if err != nil {
		return nil, errors.Wrap(err, "could not compute signing root")
	}

	req := &validatorpb.SignRequest{
		PublicKey:       pubKey[:],
		SigningRoot:     signingRoot[:],
		SignatureDomain: domain.SignatureDomain,
		SigningSlot:     slot,
	}
	switch e := envelope.Proto().(type) {
	case *ethpb.ExecutionPayloadEnvelope:
		req.Object = &validatorpb.SignRequest_ExecutionPayloadEnvelope{ExecutionPayloadEnvelope: e}
	case *ethpb.ExecutionPayloadEnvelopeHeze:
		req.Object = &validatorpb.SignRequest_ExecutionPayloadEnvelopeHeze{ExecutionPayloadEnvelopeHeze: e}
	default:
		return nil, errors.Errorf("unsupported execution payload envelope type %T", e)
	}
	sig, err := v.currentKeymanager().Sign(ctx, req)
	if err != nil {
		return nil, errors.Wrap(err, "could not sign execution payload envelope")
	}

	return blocks.NewSignedExecutionPayloadEnvelope(envelope, sig.Marshal())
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

	envelope, err := v.validatorClient.GetExecutionPayloadEnvelope(ctx, slot, blockRoot)
	if err != nil {
		validatorSelfBuildEnvelopeSubmissionTotal.WithLabelValues("failed").Inc()
		return errors.Wrap(err, "failed to get execution payload envelope for self-build")
	}

	if err := verifySelfBuildEnvelope(envelope, blk.Block(), bid, blockRoot); err != nil {
		validatorSelfBuildEnvelopeSubmissionTotal.WithLabelValues("failed").Inc()
		return errors.Wrap(err, "execution payload envelope does not match the proposed block")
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

func verifySelfBuildEnvelope(
	envelope interfaces.ROExecutionPayloadEnvelope,
	blk interfaces.ReadOnlyBeaconBlock,
	bid interfaces.ROExecutionPayloadBid,
	blockRoot [fieldparams.RootLength]byte,
) error {
	if envelope == nil || envelope.IsNil() {
		return errors.New("nil execution payload envelope")
	}
	if envelope.Version() != blk.Version() {
		return errors.Errorf("envelope version %s, block version %s", version.String(envelope.Version()), version.String(blk.Version()))
	}
	if envelope.Slot() != blk.Slot() {
		return errors.Errorf("envelope slot %d, block slot %d", envelope.Slot(), blk.Slot())
	}
	if envelope.BeaconBlockRoot() != blockRoot {
		return errors.Errorf("envelope beacon block root %#x, block root %#x", envelope.BeaconBlockRoot(), blockRoot)
	}
	if envelope.ParentBeaconBlockRoot() != blk.ParentRoot() {
		return errors.Errorf("envelope parent beacon block root %#x, block parent root %#x", envelope.ParentBeaconBlockRoot(), blk.ParentRoot())
	}
	if envelope.BuilderIndex() != bid.BuilderIndex() {
		return errors.Errorf("envelope builder index %d, bid builder index %d", envelope.BuilderIndex(), bid.BuilderIndex())
	}
	if envelope.BlockHash() != bid.BlockHash() {
		return errors.Errorf("envelope block hash %#x, bid block hash %#x", envelope.BlockHash(), bid.BlockHash())
	}
	if envelope.ParentBlockHash() != bid.ParentBlockHash() {
		return errors.Errorf("envelope parent block hash %#x, bid parent block hash %#x", envelope.ParentBlockHash(), bid.ParentBlockHash())
	}
	payload, err := envelope.Execution()
	if err != nil {
		return errors.Wrap(err, "could not get execution payload")
	}
	if payload.GasLimit() != bid.GasLimit() {
		return errors.Errorf("payload gas limit %d, bid gas limit %d", payload.GasLimit(), bid.GasLimit())
	}
	if prevRandao := bid.PrevRandao(); !bytes.Equal(payload.PrevRandao(), prevRandao[:]) {
		return errors.Errorf("payload prev randao %#x, bid prev randao %#x", payload.PrevRandao(), prevRandao)
	}
	requestsRoot, err := envelope.ExecutionRequestsRoot()
	if err != nil {
		return errors.Wrap(err, "could not compute execution requests root")
	}
	if requestsRoot != bid.ExecutionRequestsRoot() {
		return errors.Errorf("envelope execution requests root %#x, bid execution requests root %#x", requestsRoot, bid.ExecutionRequestsRoot())
	}
	return nil
}
