package validator

import (
	"context"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/kzg"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/io/logs"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// storeExecutionPayloadEnvelope creates and caches the execution payload envelope
// after the block is fully built (state root set), returning the envelope for the caller to bundle.
func (vs *Server) storeExecutionPayloadEnvelope(
	sBlk interfaces.SignedBeaconBlock,
	local *consensusblocks.GetPayloadResponse,
) (*ethpb.ExecutionPayloadEnvelope, error) {
	blockRoot, err := sBlk.Block().HashTreeRoot()
	if err != nil {
		return nil, errors.Wrap(err, "could not compute block hash tree root")
	}

	payload := extractExecutionPayloadGloas(local)

	parentRoot := sBlk.Block().ParentRoot()
	envelope := &ethpb.ExecutionPayloadEnvelope{
		Payload:               payload,
		ExecutionRequests:     local.ExecutionRequestsGloas,
		BuilderIndex:          params.BeaconConfig().BuilderIndexSelfBuild,
		BeaconBlockRoot:       blockRoot[:],
		ParentBeaconBlockRoot: parentRoot[:],
	}

	// Precompute sidecars here (during ProposeBeaconBlock slack) so publish stays fast.
	var roSidecars []consensusblocks.RODataColumn
	if bundle := local.BlobsBundler; bundle != nil && len(bundle.GetBlobs()) > 0 {
		cellsPerBlob, proofsPerBlob, err := peerdas.ComputeCellsAndProofsFromFlat(bundle.GetBlobs(), bundle.GetProofs())
		if err != nil {
			return nil, errors.Wrap(err, "compute cells and proofs from blobs bundle")
		}
		roSidecars, err = peerdas.DataColumnSidecarsGloas(cellsPerBlob, proofsPerBlob, sBlk.Block().Slot(), blockRoot)
		if err != nil {
			return nil, errors.Wrap(err, "build gloas data column sidecars")
		}
	}

	var partialColumns []consensusblocks.PartialDataColumn
	if len(roSidecars) > 0 && vs.ExecutionEngineCaller.PartialColumnsSupported() {
		commitments, err := sBlk.Block().Body().BlobKzgCommitments()
		if err != nil {
			log.WithError(err).Error("Failed to get blob kzg commitments for partial columns")
		} else if partialColumns, err = partialColumnsFromSidecars(roSidecars, commitments); err != nil {
			log.WithError(err).Error("Failed to build partial columns")
		}
	}

	contents := &cache.ExecutionPayloadContents{
		DataColumns:    roSidecars,
		PartialColumns: partialColumns,
	}
	if slots.ToEpoch(sBlk.Block().Slot()) >= params.BeaconConfig().HezeForkEpoch {
		contents.EnvelopeHeze = consensusblocks.ExecutionPayloadEnvelopeHezeFromGloas(envelope, local.OmissionClaims)
	} else {
		contents.Envelope = envelope
	}
	vs.ExecutionPayloadEnvelopeCache.Set(contents)
	return envelope, nil
}

func extractExecutionPayloadGloas(local *consensusblocks.GetPayloadResponse) *enginev1.ExecutionPayloadGloas {
	if local == nil || local.ExecutionData == nil || local.ExecutionData.IsNil() {
		return nil
	}
	if p, ok := local.ExecutionData.Proto().(*enginev1.ExecutionPayloadGloas); ok {
		return p
	}
	return nil
}

// errEnvelopeClientTooOld is returned by the V1 envelope methods. ExecutionPayloadGloas now carries
// its transactions as a ProgressiveTransactionList under a new protobuf tag; a validator client
// still calling V1 predates that change and would decode every envelope with an empty transaction
// list, sign it, and publish a payload that cannot execute. Failing here surfaces the version skew
// in the validator's log instead.
var errEnvelopeClientTooOld = status.Error(codes.FailedPrecondition,
	"validator client is too old for this beacon node: Gloas execution payload envelopes require "+
		"GetExecutionPayloadEnvelopeV2/PublishExecutionPayloadEnvelopeV2; upgrade the validator client")

// errHezeEnvelopeNotSupported is returned for a Heze envelope: gRPC serves envelopes up to Gloas only.
var errHezeEnvelopeNotSupported = status.Error(codes.Unimplemented,
	"Heze execution payload envelopes are not supported over gRPC, use the beacon API")

// GetExecutionPayloadEnvelope is the pre-ProgressiveTransactionList form of
// GetExecutionPayloadEnvelopeV2 and always fails; see errEnvelopeClientTooOld.
func (vs *Server) GetExecutionPayloadEnvelope(
	_ context.Context,
	_ *ethpb.ExecutionPayloadEnvelopeRequest,
) (*ethpb.ExecutionPayloadEnvelopeResponse, error) {
	return nil, errEnvelopeClientTooOld
}

// GetExecutionPayloadEnvelopeV2 returns the cached execution payload envelope for the requested
// slot so the proposer can sign and publish it.
func (vs *Server) GetExecutionPayloadEnvelopeV2(
	ctx context.Context,
	req *ethpb.ExecutionPayloadEnvelopeRequest,
) (*ethpb.ExecutionPayloadEnvelopeResponse, error) {
	_, span := trace.StartSpan(ctx, "ProposerServer.GetExecutionPayloadEnvelopeV2")
	defer span.End()

	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request cannot be nil")
	}
	span.SetAttributes(trace.StringAttribute("slot", fmt.Sprintf("%d", req.Slot)))

	if slots.ToEpoch(req.Slot) < params.BeaconConfig().GloasForkEpoch {
		return nil, status.Errorf(codes.InvalidArgument,
			"execution payload envelopes are not supported before Gloas fork (slot %d)", req.Slot)
	}

	if slots.ToEpoch(req.Slot) >= params.BeaconConfig().HezeForkEpoch {
		return nil, errHezeEnvelopeNotSupported
	}

	contents, ok := vs.ExecutionPayloadEnvelopeCache.Contents()
	if !ok || contents.Envelope == nil || contents.Envelope.Payload.SlotNumber != req.Slot {
		return nil, status.Errorf(codes.NotFound,
			"execution payload envelope not found for slot %d", req.Slot)
	}

	return &ethpb.ExecutionPayloadEnvelopeResponse{
		Envelope: contents.Envelope,
	}, nil
}

// PublishExecutionPayloadEnvelope is the pre-ProgressiveTransactionList form of
// PublishExecutionPayloadEnvelopeV2 and always fails; see errEnvelopeClientTooOld.
func (vs *Server) PublishExecutionPayloadEnvelope(
	_ context.Context,
	_ *ethpb.GenericSignedExecutionPayloadEnvelope,
) (*emptypb.Empty, error) {
	return nil, errEnvelopeClientTooOld
}

// PublishExecutionPayloadEnvelopeV2 validates and broadcasts a signed execution payload envelope,
// called by validators after signing the envelope from GetExecutionPayloadEnvelopeV2.
func (vs *Server) PublishExecutionPayloadEnvelopeV2(
	ctx context.Context,
	req *ethpb.GenericSignedExecutionPayloadEnvelope,
) (*emptypb.Empty, error) {
	ctx, span := trace.StartSpan(ctx, "ProposerServer.PublishExecutionPayloadEnvelopeV2")
	defer span.End()

	roSigned, blobs, kzgProofs, err := vs.resolveEnvelopeToPublish(req)
	if err != nil {
		return nil, err
	}
	if err := vs.publishEnvelope(ctx, roSigned, blobs, kzgProofs); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// PublishBareExecutionPayloadEnvelope publishes a signed envelope that must match the cached one, whose
// precomputed data columns it broadcasts. The beacon API uses it for the Heze envelope, which gRPC does not carry.
func (vs *Server) PublishBareExecutionPayloadEnvelope(ctx context.Context, signed interfaces.ROSignedExecutionPayloadEnvelope) error {
	ctx, span := trace.StartSpan(ctx, "ProposerServer.PublishBareExecutionPayloadEnvelope")
	defer span.End()

	if err := vs.matchCachedEnvelope(signed); err != nil {
		return err
	}
	return vs.publishEnvelope(ctx, signed, nil, nil)
}

// publishEnvelope builds or reuses the data column sidecars, broadcasts them and the envelope, and imports both.
func (vs *Server) publishEnvelope(ctx context.Context, roSigned interfaces.ROSignedExecutionPayloadEnvelope, blobs, kzgProofs [][]byte) error {
	span := trace.FromContext(ctx)
	start := time.Now()

	msg, err := roSigned.Envelope()
	if err != nil {
		return status.Errorf(codes.InvalidArgument, "invalid execution payload envelope: %v", err)
	}

	envSlot := msg.Slot()
	if slots.ToEpoch(envSlot) < params.BeaconConfig().GloasForkEpoch {
		return status.Errorf(codes.InvalidArgument,
			"execution payload envelopes are not supported before Gloas fork (slot %d)", envSlot)
	}

	beaconBlockRoot := msg.BeaconBlockRoot()
	span.SetAttributes(
		trace.StringAttribute("slot", fmt.Sprintf("%d", envSlot)),
		trace.StringAttribute("builderIndex", fmt.Sprintf("%d", msg.BuilderIndex())),
		trace.StringAttribute("beaconBlockRoot", fmt.Sprintf("%#x", beaconBlockRoot[:8])),
	)

	log := log.WithFields(logrus.Fields{
		"slot":            envSlot,
		"builderIndex":    logs.BuilderIndexLabel(msg.BuilderIndex()),
		"beaconBlockRoot": fmt.Sprintf("%#x", beaconBlockRoot[:8]),
	})
	log.Debug("Publishing execution payload envelope")

	// KZG verification stays synchronous, never gossip unverified sidecars. A cached-root match means
	// the columns were built locally from the engine's own bundle, so verification is skipped.
	var sidecars []consensusblocks.RODataColumn
	var partialColumns []consensusblocks.PartialDataColumn
	envelopeRoot, err := envelopeMessageRoot(roSigned)
	if err != nil {
		return status.Errorf(codes.Internal, "could not hash submitted envelope: %v", err)
	}
	if cachedSidecars, cachedPartials, ok := vs.cachedDataColumns(envelopeRoot); ok {
		sidecars = cachedSidecars
		partialColumns = cachedPartials
	} else if len(blobs) > 0 {
		sidecars, partialColumns, err = vs.sidecarsFromContents(blobs, kzgProofs, envSlot, beaconBlockRoot)
		if err != nil {
			return status.Errorf(codes.InvalidArgument, "invalid execution payload envelope contents: %v", err)
		}
	}

	// Locally built or verified above, safe to upgrade.
	verifiedSidecars := make([]consensusblocks.VerifiedRODataColumn, 0, len(sidecars))
	for _, sidecar := range sidecars {
		verifiedSidecars = append(verifiedSidecars, consensusblocks.NewVerifiedRODataColumn(sidecar))
	}
	if len(verifiedSidecars) > 0 {
		log.WithFields(logrus.Fields{
			"columns":  len(sidecars),
			"partials": len(partialColumns),
		}).Debug("Broadcasting Gloas data column sidecars")
		if err := vs.P2P.BroadcastDataColumnSidecars(ctx, verifiedSidecars, partialColumns); err != nil {
			log.WithError(err).Error("Failed to broadcast Gloas data column sidecars")
		}
	}

	if err := vs.P2P.Broadcast(ctx, roSigned.Proto()); err != nil {
		return status.Errorf(codes.Internal, "failed to broadcast execution payload envelope: %v", err)
	}

	// Import in the background so the reveal is not delayed past the PTC deadline.
	go vs.importPublishedEnvelope(log, verifiedSidecars, roSigned)

	log.WithField("duration", time.Since(start)).Info("Published execution payload envelope")

	return nil
}

// Sidecars first, the DA check needs them.
func (vs *Server) importPublishedEnvelope(log *logrus.Entry, sidecars []consensusblocks.VerifiedRODataColumn, signed interfaces.ROSignedExecutionPayloadEnvelope) {
	start := time.Now()
	if len(sidecars) > 0 {
		if err := vs.DataColumnReceiver.ReceiveDataColumns(sidecars); err != nil {
			log.WithError(err).Error("Failed to receive data columns for published envelope")
		}
	}
	if err := vs.ExecutionPayloadEnvelopeReceiver.ReceiveExecutionPayloadEnvelope(vs.Ctx, signed); err != nil {
		log.WithError(err).Error("Failed to import published execution payload envelope")
		return
	}
	log.WithField("duration", time.Since(start)).Debug("Imported published execution payload envelope")
}

// cachedDataColumns returns the precomputed data columns and partial columns when the published
// envelope is the cached one, matched by envelope root so a same-slot candidate's columns are never reused.
func (vs *Server) cachedDataColumns(submittedRoot [32]byte) ([]consensusblocks.RODataColumn, []consensusblocks.PartialDataColumn, bool) {
	cached, ok := vs.ExecutionPayloadEnvelopeCache.Contents()
	if !ok {
		return nil, nil, false
	}
	cachedRoot, err := cachedEnvelopeRoot(cached)
	if err != nil {
		return nil, nil, false
	}
	if cachedRoot != submittedRoot {
		return nil, nil, false
	}
	return cached.DataColumns, cached.PartialColumns, true
}

// resolveEnvelopeToPublish extracts the Gloas signed envelope plus any caller-supplied blobs. The stateful
// signed_envelope arm must match the cached envelope so its precomputed data columns apply.
func (vs *Server) resolveEnvelopeToPublish(req *ethpb.GenericSignedExecutionPayloadEnvelope) (interfaces.ROSignedExecutionPayloadEnvelope, [][]byte, [][]byte, error) {
	var (
		signed           interfaces.ROSignedExecutionPayloadEnvelope
		blobs, kzgProofs [][]byte
		err              error
	)

	switch {
	case req.GetContents() != nil:
		c := req.GetContents()
		signed, err = consensusblocks.WrappedROSignedExecutionPayloadEnvelope(c.SignedExecutionPayloadEnvelope)
		blobs, kzgProofs = c.Blobs, c.KzgProofs
	case req.GetSignedEnvelope() != nil:
		signed, err = consensusblocks.WrappedROSignedExecutionPayloadEnvelope(req.GetSignedEnvelope())
	default:
		return nil, nil, nil, status.Error(codes.InvalidArgument, "generic signed execution payload envelope must set contents or signed_envelope")
	}
	if err != nil {
		return nil, nil, nil, status.Error(codes.InvalidArgument, "signed envelope or payload cannot be nil")
	}
	env, err := signed.Envelope()
	if err != nil {
		return nil, nil, nil, status.Errorf(codes.InvalidArgument, "invalid execution payload envelope: %v", err)
	}
	if slots.ToEpoch(env.Slot()) >= params.BeaconConfig().HezeForkEpoch {
		return nil, nil, nil, errHezeEnvelopeNotSupported
	}
	if req.GetSignedEnvelope() != nil {
		if err := vs.matchCachedEnvelope(signed); err != nil {
			return nil, nil, nil, err
		}
	}
	return signed, blobs, kzgProofs, nil
}

// matchCachedEnvelope checks that the signed envelope is the cached one, so the cached blob data applies.
func (vs *Server) matchCachedEnvelope(signed interfaces.ROSignedExecutionPayloadEnvelope) error {
	cached, ok := vs.ExecutionPayloadEnvelopeCache.Contents()
	if !ok {
		return status.Error(codes.FailedPrecondition, "envelope without blob data was submitted but the beacon node has no cached blobs and KZG proofs")
	}
	cachedRoot, err := cachedEnvelopeRoot(cached)
	if err != nil {
		return status.Errorf(codes.Internal, "could not hash cached envelope: %v", err)
	}
	submittedRoot, err := envelopeMessageRoot(signed)
	if err != nil {
		return status.Errorf(codes.Internal, "could not hash submitted envelope: %v", err)
	}
	if cachedRoot != submittedRoot {
		return status.Error(codes.InvalidArgument, "cached execution payload envelope does not match submitted envelope")
	}
	return nil
}

// cachedEnvelopeRoot returns the hash tree root of the cached envelope of either fork.
func cachedEnvelopeRoot(cached *cache.ExecutionPayloadContents) ([32]byte, error) {
	if cached.EnvelopeHeze != nil {
		return cached.EnvelopeHeze.HashTreeRoot()
	}
	return cached.Envelope.HashTreeRoot()
}

// envelopeMessageRoot returns the hash tree root of the envelope message of either fork.
func envelopeMessageRoot(signed interfaces.ROSignedExecutionPayloadEnvelope) ([32]byte, error) {
	switch m := signed.Proto().(type) {
	case *ethpb.SignedExecutionPayloadEnvelope:
		return m.Message.HashTreeRoot()
	case *ethpb.SignedExecutionPayloadEnvelopeHeze:
		return m.Message.HashTreeRoot()
	default:
		return [32]byte{}, errors.Errorf("unexpected envelope type %T", m)
	}
}

// sidecarsFromContents verifies caller-supplied blobs+KZG proofs (stateless publish) and builds the
// data column sidecars for the slot, plus partial columns when partial-column support is enabled.
// The publish path upgrades them to "verified" without re-checking.
func (vs *Server) sidecarsFromContents(blobs, kzgProofs [][]byte, slot primitives.Slot, blockRoot [32]byte) ([]consensusblocks.RODataColumn, []consensusblocks.PartialDataColumn, error) {
	commitments, err := verifyCellProofs(blobs, kzgProofs)
	if err != nil {
		return nil, nil, errors.Wrap(err, "kzg verification failed")
	}
	cellsPerBlob, proofsPerBlob, err := peerdas.ComputeCellsAndProofsFromFlat(blobs, kzgProofs)
	if err != nil {
		return nil, nil, errors.Wrap(err, "compute cells and proofs")
	}
	sidecars, err := peerdas.DataColumnSidecarsGloas(cellsPerBlob, proofsPerBlob, slot, blockRoot)
	if err != nil {
		return nil, nil, errors.Wrap(err, "DataColumnSidecarsGloas")
	}

	var partialColumns []consensusblocks.PartialDataColumn
	if vs.ExecutionEngineCaller.PartialColumnsSupported() {
		partialColumns, err = partialColumnsFromSidecars(sidecars, commitments)
		if err != nil {
			return nil, nil, errors.Wrap(err, "partialColumnsFromSidecars")
		}
	}
	return sidecars, partialColumns, nil
}

// verifyCellProofs derives the KZG commitment for each blob and batch-verifies the cell proofs
// against them, returning the commitments so callers can seed Gloas sidecars (which carry none inline).
func verifyCellProofs(blobs, flatProofs [][]byte) ([][]byte, error) {
	commitments := make([][]byte, len(blobs))
	for i, blob := range blobs {
		if len(blob) != kzg.BytesPerBlob {
			return nil, errors.Errorf("blob %d has wrong size %d", i, len(blob))
		}
		var b kzg.Blob
		copy(b[:], blob)
		c, err := kzg.BlobToKZGCommitment(&b)
		if err != nil {
			return nil, errors.Wrapf(err, "compute kzg commitment for blob %d", i)
		}
		commitments[i] = c[:]
	}
	if err := kzg.VerifyCellKZGProofBatchFromBlobData(blobs, commitments, flatProofs, fieldparams.NumberOfColumns); err != nil {
		return nil, errors.Wrap(err, "VerifyCellKZGProofBatchFromBlobData")
	}
	return commitments, nil
}

func partialColumnsFromSidecars(sidecars []consensusblocks.RODataColumn, commitments [][]byte) ([]consensusblocks.PartialDataColumn, error) {
	partialColumns := make([]consensusblocks.PartialDataColumn, 0, len(sidecars))
	for i := range sidecars {
		sidecars[i].SetBidCommitments(commitments)
		pc, err := consensusblocks.NewPartialDataColumnFromVerifiedRODataColumn(consensusblocks.NewVerifiedRODataColumn(sidecars[i]))
		if err != nil {
			return nil, errors.Wrap(err, "partial column from verified ro data column")
		}
		partialColumns = append(partialColumns, pc)
	}
	return partialColumns, nil
}

// setParentExecutionRequests populates the parent_execution_requests field
// in the block body based on the parent's execution payload envelope.
func (vs *Server) setParentExecutionRequests(ctx context.Context, sBlk interfaces.SignedBeaconBlock, head state.BeaconState, parentFull bool) error {
	if head.Version() < version.Gloas {
		return sBlk.SetParentExecutionRequests(&enginev1.ExecutionRequestsGloas{})
	}

	parentRoot := sBlk.Block().ParentRoot()
	parentSlot, err := vs.ForkchoiceFetcher.RecentBlockSlot(parentRoot)
	if err != nil {
		return errors.Wrap(err, "could not get parent block slot")
	}
	if slots.ToEpoch(parentSlot) < params.BeaconConfig().GloasForkEpoch || !parentFull {
		return sBlk.SetParentExecutionRequests(&enginev1.ExecutionRequestsGloas{})
	}

	// TODO: replace DB lookup with a single-entry cache (blockroot → envelope).
	signedEnvelope, err := vs.BeaconDB.ExecutionPayloadEnvelope(ctx, parentRoot)
	if err != nil {
		return errors.Wrap(err, "could not get parent execution payload envelope")
	}
	env, err := signedEnvelope.Envelope()
	if err != nil {
		return errors.Wrap(err, "could not get parent execution payload envelope")
	}
	return sBlk.SetParentExecutionRequests(env.ExecutionRequests())
}
