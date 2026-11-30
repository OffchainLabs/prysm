package validator

import (
	"context"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/kzg"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification/segmentauth"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/io/logs"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
)

// envelopeFallbackCounter counts the segments-only publishes (the default with the segment path)
// that sent the whole envelope, by the reason the segments did not go out, and under
// fallback-failed those whose whole envelope also failed.
var envelopeFallbackCounter = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "execution_payload_segment_fallback_total",
	Help: "Payload-only publishes that sent the whole execution payload envelope, by reason; fallback-failed counts those whose whole envelope also failed.",
}, []string{"reason"})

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

	vs.ExecutionPayloadEnvelopeCache.Set(&cache.ExecutionPayloadContents{
		Envelope:       envelope,
		DataColumns:    roSidecars,
		PartialColumns: partialColumns,
	})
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

	contents, ok := vs.ExecutionPayloadEnvelopeCache.Contents()
	if !ok || contents.Envelope.Payload.SlotNumber != req.Slot {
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
	start := time.Now()

	signed, blobs, kzgProofs, err := vs.resolveEnvelopeToPublish(req)
	if err != nil {
		return nil, err
	}

	envSlot := primitives.Slot(signed.Message.Payload.SlotNumber)
	if slots.ToEpoch(envSlot) < params.BeaconConfig().GloasForkEpoch {
		return nil, status.Errorf(codes.InvalidArgument,
			"execution payload envelopes are not supported before Gloas fork (slot %d)", envSlot)
	}

	beaconBlockRoot := bytesutil.ToBytes32(signed.Message.BeaconBlockRoot)
	span.SetAttributes(
		trace.StringAttribute("slot", fmt.Sprintf("%d", envSlot)),
		trace.StringAttribute("builderIndex", fmt.Sprintf("%d", signed.Message.BuilderIndex)),
		trace.StringAttribute("beaconBlockRoot", fmt.Sprintf("%#x", beaconBlockRoot[:8])),
	)

	log := log.WithFields(logrus.Fields{
		"slot":            envSlot,
		"builderIndex":    logs.BuilderIndexLabel(signed.Message.BuilderIndex),
		"beaconBlockRoot": fmt.Sprintf("%#x", beaconBlockRoot[:8]),
	})
	log.Debug("Publishing execution payload envelope")

	// KZG verification stays synchronous, never gossip unverified sidecars. A cached-root match means
	// the columns were built locally from the engine's own bundle, so verification is skipped.
	var sidecars []consensusblocks.RODataColumn
	var partialColumns []consensusblocks.PartialDataColumn
	if cachedSidecars, cachedPartials, ok := vs.cachedDataColumns(signed.Message); ok {
		sidecars = cachedSidecars
		partialColumns = cachedPartials
	} else if len(blobs) > 0 {
		sidecars, partialColumns, err = vs.sidecarsFromContents(blobs, kzgProofs, envSlot, beaconBlockRoot)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid execution payload envelope contents: %v", err)
		}
	}

	roSigned, err := consensusblocks.WrappedROSignedExecutionPayloadEnvelope(signed)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "could not wrap signed envelope: %v", err)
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

	payloadOnly := features.Get().SeacastSegmentsOnly()
	if payloadOnly {
		if err := vs.publishPayloadOnly(ctx, log, signed, beaconBlockRoot); err != nil {
			return nil, status.Errorf(codes.Internal, "failed to broadcast execution payload envelope: %v", err)
		}
	} else if err := vs.P2P.Broadcast(ctx, signed); err != nil {
		return nil, status.Errorf(codes.Internal, "failed to broadcast execution payload envelope: %v", err)
	}

	// Import in the background so the reveal is not delayed past the PTC deadline.
	go vs.importPublishedEnvelope(log, verifiedSidecars, roSigned)

	if !payloadOnly {
		// Segments go out in addition to the whole envelope, never instead of it. Peers that do
		// not subscribe to the segment topic must still receive the payload, and the feature can
		// be turned off network-wide without stranding anyone. Off the RPC path, so a slow
		// segment publish cannot hold the validator's call; the context keeps the request's
		// values but not its cancellation, which fires when this handler returns.
		go vs.publishEnvelopeSegments(context.WithoutCancel(ctx), log, signed)
	}

	log.WithField("duration", time.Since(start)).Info("Published execution payload envelope")

	return &emptypb.Empty{}, nil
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
func (vs *Server) cachedDataColumns(envelope *ethpb.ExecutionPayloadEnvelope) ([]consensusblocks.RODataColumn, []consensusblocks.PartialDataColumn, bool) {
	cached, ok := vs.ExecutionPayloadEnvelopeCache.Contents()
	if !ok || cached.Envelope == nil {
		return nil, nil, false
	}
	cachedRoot, err := cached.Envelope.HashTreeRoot()
	if err != nil {
		return nil, nil, false
	}
	submittedRoot, err := envelope.HashTreeRoot()
	if err != nil {
		return nil, nil, false
	}
	if cachedRoot != submittedRoot {
		return nil, nil, false
	}
	return cached.DataColumns, cached.PartialColumns, true
}

// resolveEnvelopeToPublish extracts the signed envelope plus any caller-supplied blobs. The stateful
// signed_envelope arm must match the cached envelope so its precomputed data columns apply.
func (vs *Server) resolveEnvelopeToPublish(req *ethpb.GenericSignedExecutionPayloadEnvelope) (*ethpb.SignedExecutionPayloadEnvelope, [][]byte, [][]byte, error) {
	switch {
	case req.GetContents() != nil:
		c := req.GetContents()
		if c.SignedExecutionPayloadEnvelope == nil || c.SignedExecutionPayloadEnvelope.Message == nil ||
			c.SignedExecutionPayloadEnvelope.Message.Payload == nil {
			return nil, nil, nil, status.Error(codes.InvalidArgument, "signed envelope or payload cannot be nil")
		}
		return c.SignedExecutionPayloadEnvelope, c.Blobs, c.KzgProofs, nil
	case req.GetSignedEnvelope() != nil:
		signed := req.GetSignedEnvelope()
		if signed.Message == nil || signed.Message.Payload == nil {
			return nil, nil, nil, status.Error(codes.InvalidArgument, "signed envelope or payload cannot be nil")
		}
		cached, ok := vs.ExecutionPayloadEnvelopeCache.Contents()
		if !ok || cached.Envelope == nil {
			return nil, nil, nil, status.Error(codes.FailedPrecondition, "envelope without blob data was submitted but the beacon node has no cached blobs and KZG proofs")
		}
		cachedRoot, err := cached.Envelope.HashTreeRoot()
		if err != nil {
			return nil, nil, nil, status.Errorf(codes.Internal, "could not hash cached envelope: %v", err)
		}
		submittedRoot, err := signed.Message.HashTreeRoot()
		if err != nil {
			return nil, nil, nil, status.Errorf(codes.Internal, "could not hash submitted envelope: %v", err)
		}
		if cachedRoot != submittedRoot {
			return nil, nil, nil, status.Error(codes.InvalidArgument, "cached execution payload envelope does not match submitted envelope")
		}
		return signed, nil, nil, nil
	default:
		return nil, nil, nil, status.Error(codes.InvalidArgument, "generic signed execution payload envelope must set contents or signed_envelope")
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
	return sBlk.SetParentExecutionRequests(signedEnvelope.Message.ExecutionRequests)
}

// publishEnvelopeSegments broadcasts the envelope, a Gloas or a PQ one, as authenticated gossip
// segments.
//
// Runs in its own goroutine, after the whole envelope has gone out. Every failure here is logged
// and swallowed: a node that cannot segment is merely not helping, and failing the publish call
// would turn an optimisation into a proposal failure.
func (vs *Server) publishEnvelopeSegments(
	ctx context.Context,
	log *logrus.Entry,
	signed proto.Message,
) {
	if !features.Get().EnableSegmentedPayloadGossip {
		return
	}
	// The default segmentation, until the bid carries the one the builder committed to.
	segs, err := segmentauth.SegmentMessagesForEnvelope(signed, segmentauth.DefaultParams())
	if err != nil {
		// Segmentation that fails here would also fail on every peer, so publishing the
		// segments anyway would only earn us invalid-message penalties.
		log.WithError(err).Warn("Could not derive payload segments, publishing envelope unsegmented")
		return
	}
	if err := vs.P2P.BroadcastSegments(ctx, segs); err != nil {
		if errors.Is(err, p2p.ErrSegmentsNoPeers) {
			// Not helping, not failing: the whole envelope has gone out.
			log.Debug("No peers on the segment topic, envelope published unsegmented")
			return
		}
		log.WithError(err).Warn("Could not broadcast execution payload segments")
		return
	}
	log.WithField("segments", len(segs)).Debug("Broadcast execution payload segments")
}

// The reasons a segments-only publish falls back to the whole envelope, and the counter's label for
// a fallback that also failed.
const (
	fallbackSegmentError = "segment-error" // the envelope could not be segmented
	fallbackNoPeers      = "no-peers"      // the segment topic has no peers
	fallbackNoEnqueue    = "no-enqueue"    // the router queued the segments to no peer
	fallbackPublishError = "publish-error" // the segments could not be published for another reason
	fallbackFailed       = "fallback-failed"
)

// publishPayloadOnly sends the envelope, a Gloas or a PQ one, as segments only (the default with the
// segment path, unless --seacast-whole-copies). It runs on the RPC path, so that when the segments
// cannot go out the whole envelope still can before the call returns. Each fallback is logged with
// the slot, the block root and the reason, and counted under the reason; a whole envelope that also
// fails is counted under fallback-failed and its error returned.
func (vs *Server) publishPayloadOnly(
	ctx context.Context,
	log *logrus.Entry,
	signed proto.Message,
	blockRoot [32]byte,
) error {
	reason, err := vs.broadcastSegmentsOnly(ctx, signed)
	if err == nil {
		return nil
	}
	log.WithFields(logrus.Fields{
		"blockRoot": fmt.Sprintf("%#x", blockRoot),
		"reason":    reason,
	}).WithError(err).Warn("Segments not sent, publishing the whole execution payload envelope")
	envelopeFallbackCounter.WithLabelValues(reason).Inc()
	if err := vs.P2P.Broadcast(ctx, signed); err != nil {
		envelopeFallbackCounter.WithLabelValues(fallbackFailed).Inc()
		return err
	}
	return nil
}

// broadcastSegmentsOnly segments the envelope and publishes the segments, and on failure returns
// the fallback's reason with the error.
func (vs *Server) broadcastSegmentsOnly(ctx context.Context, signed proto.Message) (string, error) {
	// The default segmentation, until the bid carries the one the builder committed to.
	segs, err := segmentauth.SegmentMessagesForEnvelope(signed, segmentauth.DefaultParams())
	if err != nil {
		return fallbackSegmentError, err
	}
	err = vs.P2P.BroadcastSegments(ctx, segs)
	switch {
	case err == nil:
		return "", nil
	case errors.Is(err, p2p.ErrSegmentsNoPeers):
		return fallbackNoPeers, err
	case errors.Is(err, p2p.ErrSegmentsNotEnqueued):
		return fallbackNoEnqueue, err
	default:
		return fallbackPublishError, err
	}
}
