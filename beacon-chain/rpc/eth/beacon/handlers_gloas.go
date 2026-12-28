package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/shared"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// GetExecutionPayloadEnvelope retrieves a full execution payload envelope by beacon block root.
// The blinded envelope is fetched from the DB and the full execution payload is reconstructed
// from the EL via eth_getBlockByHash.
func (s *Server) GetExecutionPayloadEnvelope(w http.ResponseWriter, r *http.Request) {
	ctx, span := trace.StartSpan(r.Context(), "beacon.GetExecutionPayloadEnvelope")
	defer span.End()

	blockID := r.PathValue("block_id")
	if blockID == "" {
		httputil.HandleError(w, "block_id is required in URL params", http.StatusBadRequest)
		return
	}

	root, err := s.Blocker.BlockRoot(ctx, []byte(blockID))
	if !shared.WriteBlockRootFetchError(w, err) {
		return
	}

	blinded, err := s.BeaconDB.ExecutionPayloadEnvelope(ctx, root)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			httputil.HandleError(w, "execution payload envelope not found", http.StatusNotFound)
			return
		}
		httputil.HandleError(w, "could not retrieve execution payload envelope: "+err.Error(), http.StatusInternalServerError)
		return
	}
	full, err := s.ExecutionReconstructor.ReconstructExecutionPayloadEnvelope(ctx, blinded)
	if err != nil {
		httputil.HandleError(w, "could not reconstruct execution payload envelope: "+err.Error(), http.StatusInternalServerError)
		return
	}

	envelope, err := full.Envelope()
	if err != nil {
		httputil.HandleError(w, "could not read execution payload envelope: "+err.Error(), http.StatusInternalServerError)
		return
	}
	v := version.String(envelope.Version())
	w.Header().Set(api.VersionHeader, v)

	if httputil.RespondWithSsz(r) {
		sszBytes, err := full.MarshalSSZ()
		if err != nil {
			httputil.HandleError(w, "could not marshal envelope to SSZ: "+err.Error(), http.StatusInternalServerError)
			return
		}
		httputil.WriteSsz(w, sszBytes)
		return
	}

	isOptimistic, err := s.OptimisticModeFetcher.IsOptimisticForRoot(ctx, root)
	if err != nil {
		httputil.HandleError(w, "could not check optimistic status: "+err.Error(), http.StatusInternalServerError)
		return
	}
	finalized := s.FinalizationFetcher.IsFinalized(ctx, root)

	jsonEnvelope, err := structs.SignedExecutionPayloadEnvelopeJSON(full.Proto())
	if err != nil {
		httputil.HandleError(w, "could not convert envelope to JSON: "+err.Error(), http.StatusInternalServerError)
		return
	}
	httputil.WriteJson(w, &structs.GetExecutionPayloadEnvelopeResponse{
		Version:             v,
		ExecutionOptimistic: isOptimistic,
		Finalized:           finalized,
		Data:                jsonEnvelope,
	})
}

// PublishExecutionPayloadEnvelope broadcasts a signed envelope. Eth-Blob-Data-Included selects the
// body: true=contents with blobs+proofs, false=bare signed envelope (BN attaches cached blob data).
func (s *Server) PublishExecutionPayloadEnvelope(w http.ResponseWriter, r *http.Request) {
	ctx, span := trace.StartSpan(r.Context(), "beacon.PublishExecutionPayloadEnvelope")
	defer span.End()
	if shared.IsSyncing(ctx, w, s.SyncChecker, s.HeadFetcher, s.TimeFetcher, s.OptimisticModeFetcher) {
		return
	}
	versionHeader := r.Header.Get(api.VersionHeader)
	if versionHeader == "" {
		httputil.HandleError(w, api.VersionHeader+" header is required", http.StatusBadRequest)
		return
	}
	v, err := version.FromString(versionHeader)
	if err != nil || v < version.Gloas {
		httputil.HandleError(w, api.VersionHeader+" header must be gloas or later", http.StatusBadRequest)
		return
	}
	blobDataHeader := r.Header.Get(api.BlobDataIncludedHeader)
	if blobDataHeader == "" {
		httputil.HandleError(w, api.BlobDataIncludedHeader+" header is required", http.StatusBadRequest)
		return
	}
	blobDataIncluded, err := strconv.ParseBool(blobDataHeader)
	if err != nil {
		httputil.HandleError(w, "invalid "+api.BlobDataIncludedHeader+" value: "+err.Error(), http.StatusBadRequest)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		httputil.HandleError(w, "could not read request body: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Eth-Blob-Data-Included selects the body: the signed envelope with its blobs and KZG proofs
	// (stateless), or the signed envelope alone, for which the BN attaches the cached blob data.
	var generic *eth.GenericSignedExecutionPayloadEnvelope
	if httputil.IsRequestSsz(r) {
		generic, err = structs.GenericSignedExecutionPayloadEnvelopeFromSSZ(v, blobDataIncluded, body)
	} else {
		generic, err = structs.GenericSignedExecutionPayloadEnvelopeFromJSON(v, blobDataIncluded, body)
	}
	if err != nil {
		httputil.HandleError(w, "could not decode signed execution payload envelope: "+err.Error(), http.StatusBadRequest)
		return
	}
	signed, _, _, _, err := consensusblocks.UnpackGenericSignedExecutionPayloadEnvelope(generic)
	if err != nil {
		httputil.HandleError(w, "invalid signed execution payload envelope: "+err.Error(), http.StatusBadRequest)
		return
	}
	if !s.validateEnvelopeBroadcast(ctx, w, r, signed) {
		return
	}

	// The cached-envelope match (and the cache-miss 400) happens in the v1alpha1 server, shared
	// with the gRPC path, which also verifies the blobs and broadcasts the data column sidecars.
	if _, err := s.V1Alpha1ValidatorServer.PublishExecutionPayloadEnvelopeV2(ctx, generic); err != nil {
		writeEnvelopePublishError(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// writeEnvelopePublishError maps the v1alpha1 publish outcome to the spec status codes,
// InvalidArgument/FailedPrecondition -> 400.
func writeEnvelopePublishError(w http.ResponseWriter, err error) {
	if st, ok := status.FromError(err); ok {
		switch st.Code() {
		case codes.InvalidArgument, codes.FailedPrecondition:
			httputil.HandleError(w, st.Message(), http.StatusBadRequest)
		default:
			httputil.HandleError(w, st.Message(), http.StatusInternalServerError)
		}
		return
	}
	httputil.HandleError(w, "could not publish execution payload envelope: "+err.Error(), http.StatusInternalServerError)
}

// validateEnvelopeBroadcast applies broadcast_validation semantics to an
// envelope publish before it is broadcast to gossip. Spec: beacon-APIs #580.
// Writes the HTTP error and returns false on failure: 400 for validation
// failures, 500 for internal errors.
//   - gossip (default): the REJECT-class gossip checks (slot, bid consistency,
//     builder signature) against the envelope's beacon block.
//   - consensus: full envelope consensus checks against the head state. Submission
//     path requires envRoot to equal head.
//   - consensus_and_equivocation: consensus + reject if a different beacon
//     block at the envelope's slot has already been received.
func (s *Server) validateEnvelopeBroadcast(ctx context.Context, w http.ResponseWriter, r *http.Request, signed interfaces.ROSignedExecutionPayloadEnvelope) bool {
	level := r.URL.Query().Get(broadcastValidationQueryParam)
	switch level {
	case "", broadcastValidationGossip:
		return s.validateEnvelopeGossip(ctx, w, signed)
	case broadcastValidationConsensus, broadcastValidationConsensusAndEquivocation:
	default:
		httputil.HandleError(w, fmt.Sprintf("invalid %s value: %q", broadcastValidationQueryParam, level), http.StatusBadRequest)
		return false
	}

	envelope, err := signed.Envelope()
	if err != nil {
		httputil.HandleError(w, "invalid signed envelope: "+err.Error(), http.StatusBadRequest)
		return false
	}
	envSlot := envelope.Slot()
	envRoot := envelope.BeaconBlockRoot()

	if level == broadcastValidationConsensusAndEquivocation {
		// CanonicalNodeAtSlot's bool means "payload full", not "node found" — at the
		// wall clock slot it is always false. A non-zero root is the found signal.
		canonRoot, _ := s.ForkchoiceFetcher.CanonicalNodeAtSlot(envSlot)
		if canonRoot != ([32]byte{}) && canonRoot != envRoot {
			err := errors.Wrapf(errEquivocatedBlock, "another block for slot %d already exists in fork choice", envSlot)
			httputil.HandleError(w, err.Error(), http.StatusBadRequest)
			return false
		}
	}

	// Submission path: envelope must be for the current head.
	headRoot, err := s.HeadFetcher.HeadRoot(ctx)
	if err != nil {
		httputil.HandleError(w, "could not get head root: "+err.Error(), http.StatusInternalServerError)
		return false
	}
	if !bytes.Equal(headRoot, envRoot[:]) {
		httputil.HandleError(w, fmt.Sprintf("envelope beacon block root %#x is not canonical head", envRoot), http.StatusBadRequest)
		return false
	}
	st, err := s.HeadFetcher.HeadState(ctx)
	if err != nil {
		httputil.HandleError(w, "could not get head state: "+err.Error(), http.StatusInternalServerError)
		return false
	}
	if err := gloas.VerifyExecutionPayloadEnvelope(ctx, st, signed); err != nil {
		httputil.HandleError(w, "consensus validation failed: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

// validateEnvelopeGossip runs the REJECT-class gossip checks; p2p-only IGNORE checks are skipped.
// TODO: share orchestration with sync.validateExecutionPayloadEnvelope so check inputs can't drift.
func (s *Server) validateEnvelopeGossip(ctx context.Context, w http.ResponseWriter, signed interfaces.ROSignedExecutionPayloadEnvelope) bool {
	envelope, err := signed.Envelope()
	if err != nil {
		httputil.HandleError(w, "invalid signed envelope: "+err.Error(), http.StatusBadRequest)
		return false
	}
	envRoot := envelope.BeaconBlockRoot()
	v := s.PayloadEnvelopeVerifier(signed, verification.GossipExecutionPayloadEnvelopeRequirements)

	blk, err := s.Blocker.Block(ctx, envRoot[:])
	if err != nil || blk == nil {
		httputil.HandleError(w, "gossip validation failed: envelope beacon block root is unknown", http.StatusBadRequest)
		return false
	}
	// VerifyBlockRootValid is skipped: the bad-block cache is sync-only and a bad root can't be canonical.
	if err := v.VerifySlotMatchesBlock(blk.Block().Slot()); err != nil {
		httputil.HandleError(w, "gossip validation failed: "+err.Error(), http.StatusBadRequest)
		return false
	}

	bid, err := blk.Block().Body().ExecutionPayloadBid()
	if err != nil {
		httputil.HandleError(w, "gossip validation failed: block has no execution payload bid: "+err.Error(), http.StatusBadRequest)
		return false
	}
	if err := v.VerifyBuilderValid(bid); err != nil {
		httputil.HandleError(w, "gossip validation failed: "+err.Error(), http.StatusBadRequest)
		return false
	}
	if err := v.VerifyPayloadHash(bid); err != nil {
		httputil.HandleError(w, "gossip validation failed: "+err.Error(), http.StatusBadRequest)
		return false
	}
	if err := v.VerifyExecutionRequestsRoot(bid); err != nil {
		httputil.HandleError(w, "gossip validation failed: "+err.Error(), http.StatusBadRequest)
		return false
	}
	if err := v.VerifyExecutionRequestsLimits(); err != nil {
		httputil.HandleError(w, "gossip validation failed: "+err.Error(), http.StatusBadRequest)
		return false
	}
	if err := v.VerifyWithdrawalsLimit(); err != nil {
		httputil.HandleError(w, "gossip validation failed: "+err.Error(), http.StatusBadRequest)
		return false
	}
	parentGasLimit, err := s.ForkchoiceFetcher.GasLimit(blk.Block().ParentRoot(), bid.ParentBlockHash())
	if err := v.VerifyTransactionsLimit(bid, parentGasLimit, err == nil); err != nil {
		httputil.HandleError(w, "gossip validation failed: "+err.Error(), http.StatusBadRequest)
		return false
	}

	// VerifySignature needs the state at the envelope's block. We only have head state on
	// hand, so require the envelope to be for the canonical head rather than replaying state.
	headRoot, err := s.HeadFetcher.HeadRoot(ctx)
	if err != nil {
		httputil.HandleError(w, "could not get head root: "+err.Error(), http.StatusInternalServerError)
		return false
	}
	if !bytes.Equal(headRoot, envRoot[:]) {
		httputil.HandleError(w, "gossip validation failed: envelope beacon block root is not canonical head", http.StatusBadRequest)
		return false
	}
	// Read-only head state is the cheapest option (no copy). It only goes wrong on a long fork
	// where head diverges from the envelope's validator index position — an edge case we don't
	// support. Replaying the block's state would be correct but expensive; this endpoint is
	// trusted (attackers can't reach it, worst case is a self-inflicted DoS), so the cheap path
	// is fine for now. Worth revisiting — replay could also return a read-only state to skip the copy.
	st, err := s.HeadFetcher.HeadStateReadOnly(ctx)
	if err != nil {
		httputil.HandleError(w, "could not get head state: "+err.Error(), http.StatusInternalServerError)
		return false
	}
	if err := v.VerifySignature(ctx, st); err != nil {
		httputil.HandleError(w, "gossip validation failed: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

// PublishSignedExecutionPayloadBid broadcasts a signed execution payload bid to the P2P network.
func (s *Server) PublishSignedExecutionPayloadBid(w http.ResponseWriter, r *http.Request) {
	ctx, span := trace.StartSpan(r.Context(), "beacon.PublishSignedExecutionPayloadBid")
	defer span.End()

	if shared.IsSyncing(ctx, w, s.SyncChecker, s.HeadFetcher, s.TimeFetcher, s.OptimisticModeFetcher) {
		return
	}

	versionHeader := r.Header.Get(api.VersionHeader)
	if versionHeader == "" {
		httputil.HandleError(w, api.VersionHeader+" header is required", http.StatusBadRequest)
		return
	}

	var signedBid *eth.SignedExecutionPayloadBid
	if httputil.IsRequestSsz(r) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			httputil.HandleError(w, "Could not read request body: "+err.Error(), http.StatusBadRequest)
			return
		}
		signedBid = &eth.SignedExecutionPayloadBid{}
		if err := signedBid.UnmarshalSSZ(body); err != nil {
			httputil.HandleError(w, "Could not unmarshal SSZ: "+err.Error(), http.StatusBadRequest)
			return
		}
	} else {
		var jsonBid structs.SignedExecutionPayloadBid
		if err := json.NewDecoder(r.Body).Decode(&jsonBid); err != nil {
			if errors.Is(err, io.EOF) {
				httputil.HandleError(w, "No data submitted", http.StatusBadRequest)
				return
			}
			httputil.HandleError(w, "Could not decode request body: "+err.Error(), http.StatusBadRequest)
			return
		}
		var err error
		signedBid, err = jsonBid.ToConsensus()
		if err != nil {
			httputil.HandleError(w, "Could not convert bid to consensus type: "+err.Error(), http.StatusBadRequest)
			return
		}
	}

	// Delegate to the v1alpha1 server, which verifies the bid with the gossip rules, records it in
	// the local highest-bid cache, broadcasts it, and emits the operation feed event.
	if _, err := s.V1Alpha1ValidatorServer.SubmitSignedExecutionPayloadBid(ctx, signedBid); err != nil {
		if st, ok := status.FromError(err); ok {
			switch st.Code() {
			case codes.InvalidArgument:
				httputil.HandleError(w, st.Message(), http.StatusBadRequest)
			case codes.FailedPrecondition:
				httputil.HandleError(w, st.Message(), http.StatusBadRequest)
			case codes.Unavailable:
				httputil.HandleError(w, st.Message(), http.StatusServiceUnavailable)
			default:
				httputil.HandleError(w, st.Message(), http.StatusInternalServerError)
			}
			return
		}
		httputil.HandleError(w, "Could not submit execution payload bid: "+err.Error(), http.StatusInternalServerError)
	}
}
