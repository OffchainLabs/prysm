package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/shared"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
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

	w.Header().Set(api.VersionHeader, version.String(full.Version()))

	if httputil.RespondWithSsz(r) {
		m, ok := full.Proto().(ssz.Marshaler)
		if !ok {
			httputil.HandleError(w, "unexpected envelope type", http.StatusInternalServerError)
			return
		}
		sszBytes, err := m.MarshalSSZ()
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

	var jsonEnvelope any
	switch m := full.Proto().(type) {
	case *eth.SignedExecutionPayloadEnvelopeHeze:
		jsonEnvelope, err = structs.SignedExecutionPayloadEnvelopeHezeFromConsensus(m)
	case *eth.SignedExecutionPayloadEnvelope:
		jsonEnvelope, err = structs.SignedExecutionPayloadEnvelopeFromConsensus(m)
	default:
		err = errors.Errorf("unexpected envelope type %T", m)
	}
	if err != nil {
		httputil.HandleError(w, "could not convert envelope to JSON: "+err.Error(), http.StatusInternalServerError)
		return
	}
	httputil.WriteJson(w, &structs.GetExecutionPayloadEnvelopeResponse{
		Version:             version.String(full.Version()),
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

	if blobDataIncluded {
		s.publishEnvelopeContents(ctx, w, r, body)
		return
	}
	s.publishBareEnvelope(ctx, w, r, body)
}

// publishBareEnvelope handles the stateful flow (header=false): the body carries only the signed
// envelope and the BN attaches the blobs and KZG proofs cached at block production.
func (s *Server) publishBareEnvelope(ctx context.Context, w http.ResponseWriter, r *http.Request, body []byte) {
	if v, err := version.FromString(r.Header.Get(api.VersionHeader)); err == nil && v >= version.Heze {
		s.publishBareEnvelopeHeze(ctx, w, r, body)
		return
	}
	signed := &eth.SignedExecutionPayloadEnvelope{}
	if httputil.IsRequestSsz(r) {
		if err := signed.UnmarshalSSZ(body); err != nil {
			httputil.HandleError(w, "could not decode SSZ envelope: "+err.Error(), http.StatusBadRequest)
			return
		}
	} else {
		var jsonEnvelope structs.SignedExecutionPayloadEnvelope
		if err := json.Unmarshal(body, &jsonEnvelope); err != nil {
			httputil.HandleError(w, "could not decode JSON envelope: "+err.Error(), http.StatusBadRequest)
			return
		}
		consensus, err := jsonEnvelope.ToConsensus()
		if err != nil {
			httputil.HandleError(w, "invalid signed envelope: "+err.Error(), http.StatusBadRequest)
			return
		}
		signed = consensus
	}
	roSigned, err := consensusblocks.WrappedROSignedExecutionPayloadEnvelope(signed)
	if err != nil {
		httputil.HandleError(w, "envelope message or payload is nil", http.StatusBadRequest)
		return
	}

	if !s.validateEnvelopeBroadcast(ctx, w, r, roSigned) {
		return
	}

	// The cached-envelope match (and the cache-miss 400) happens in the v1alpha1 server, shared
	// with the gRPC path.
	generic := &eth.GenericSignedExecutionPayloadEnvelope{
		Envelope: &eth.GenericSignedExecutionPayloadEnvelope_SignedEnvelope{SignedEnvelope: signed},
	}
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

// publishEnvelopeContents handles the stateless flow (header=true).
func (s *Server) publishEnvelopeContents(ctx context.Context, w http.ResponseWriter, r *http.Request, body []byte) {
	if httputil.IsRequestSsz(r) {
		contents := &eth.SignedExecutionPayloadEnvelopeContents{}
		if err := contents.UnmarshalSSZ(body); err != nil {
			httputil.HandleError(w, "could not decode SSZ envelope contents: "+err.Error(), http.StatusBadRequest)
			return
		}
		s.publishExecutionPayloadEnvelopeContentsSSZ(ctx, w, r, contents)
		return
	}
	s.publishExecutionPayloadEnvelopeContents(ctx, w, r, body)
}

// publishExecutionPayloadEnvelopeContents handles the JSON stateless variant.
func (s *Server) publishExecutionPayloadEnvelopeContents(ctx context.Context, w http.ResponseWriter, r *http.Request, body []byte) {
	var contents structs.SignedExecutionPayloadEnvelopeContents
	if err := json.Unmarshal(body, &contents); err != nil {
		httputil.HandleError(w, "could not decode envelope contents: "+err.Error(), http.StatusBadRequest)
		return
	}
	signed, kzgProofs, blobs, err := contents.ToConsensus()
	if err != nil {
		httputil.HandleError(w, "invalid signed execution payload envelope contents: "+err.Error(), http.StatusBadRequest)
		return
	}
	s.processEnvelopeContents(ctx, w, r, signed, kzgProofs, blobs)
}

// publishExecutionPayloadEnvelopeContentsSSZ handles the SSZ stateless variant.
func (s *Server) publishExecutionPayloadEnvelopeContentsSSZ(ctx context.Context, w http.ResponseWriter, r *http.Request, contents *eth.SignedExecutionPayloadEnvelopeContents) {
	if contents == nil || contents.SignedExecutionPayloadEnvelope == nil {
		httputil.HandleError(w, "nil signed execution payload envelope contents", http.StatusBadRequest)
		return
	}
	s.processEnvelopeContents(ctx, w, r, contents.SignedExecutionPayloadEnvelope, contents.KzgProofs, contents.Blobs)
}

// processEnvelopeContents delegates the signed envelope + blobs/proofs to the v1alpha1 publish path,
// which verifies the blobs, broadcasts the data column sidecars, and publishes the envelope.
func (s *Server) processEnvelopeContents(ctx context.Context, w http.ResponseWriter, r *http.Request, signed *eth.SignedExecutionPayloadEnvelope, kzgProofs, blobs [][]byte) {
	roSigned, err := consensusblocks.WrappedROSignedExecutionPayloadEnvelope(signed)
	if err != nil {
		httputil.HandleError(w, "invalid signed envelope: "+err.Error(), http.StatusBadRequest)
		return
	}
	if !s.validateEnvelopeBroadcast(ctx, w, r, roSigned) {
		return
	}

	generic := &eth.GenericSignedExecutionPayloadEnvelope{
		Envelope: &eth.GenericSignedExecutionPayloadEnvelope_Contents{
			Contents: &eth.SignedExecutionPayloadEnvelopeContents{
				SignedExecutionPayloadEnvelope: signed,
				KzgProofs:                      kzgProofs,
				Blobs:                          blobs,
			},
		},
	}
	if _, err := s.V1Alpha1ValidatorServer.PublishExecutionPayloadEnvelopeV2(ctx, generic); err != nil {
		writeEnvelopePublishError(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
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
func (s *Server) validateEnvelopeBroadcast(ctx context.Context, w http.ResponseWriter, r *http.Request, roSigned interfaces.ROSignedExecutionPayloadEnvelope) bool {
	msg, err := roSigned.Envelope()
	if err != nil {
		httputil.HandleError(w, "invalid signed envelope: "+err.Error(), http.StatusBadRequest)
		return false
	}
	if (roSigned.Version() >= version.Heze) != (slots.ToEpoch(msg.Slot()) >= params.BeaconConfig().HezeForkEpoch) {
		httputil.HandleError(w, fmt.Sprintf("%s envelope does not match the fork of slot %d", version.String(roSigned.Version()), msg.Slot()), http.StatusBadRequest)
		return false
	}
	level := r.URL.Query().Get(broadcastValidationQueryParam)
	switch level {
	case "", broadcastValidationGossip:
		return s.validateEnvelopeGossip(ctx, w, roSigned)
	case broadcastValidationConsensus, broadcastValidationConsensusAndEquivocation:
	default:
		httputil.HandleError(w, fmt.Sprintf("invalid %s value: %q", broadcastValidationQueryParam, level), http.StatusBadRequest)
		return false
	}

	envSlot := msg.Slot()
	envRoot := msg.BeaconBlockRoot()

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
	if err := gloas.VerifyExecutionPayloadEnvelope(ctx, st, roSigned); err != nil {
		httputil.HandleError(w, "consensus validation failed: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

// validateEnvelopeGossip runs the REJECT-class gossip checks; p2p-only IGNORE checks are skipped.
// TODO: share orchestration with sync.validateExecutionPayloadEnvelope so check inputs can't drift.
func (s *Server) validateEnvelopeGossip(ctx context.Context, w http.ResponseWriter, roSigned interfaces.ROSignedExecutionPayloadEnvelope) bool {
	msg, err := roSigned.Envelope()
	if err != nil {
		httputil.HandleError(w, "invalid signed envelope: "+err.Error(), http.StatusBadRequest)
		return false
	}
	v := s.PayloadEnvelopeVerifier(roSigned, verification.GossipExecutionPayloadEnvelopeRequirements)

	envRoot := msg.BeaconBlockRoot()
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
	if err := v.VerifyOmissionClaimsRoot(bid); err != nil {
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

// publishBareEnvelopeHeze is publishBareEnvelope for the Heze envelope, which carries the omission claims.
func (s *Server) publishBareEnvelopeHeze(ctx context.Context, w http.ResponseWriter, r *http.Request, body []byte) {
	signed := &eth.SignedExecutionPayloadEnvelopeHeze{}
	if httputil.IsRequestSsz(r) {
		if err := signed.UnmarshalSSZ(body); err != nil {
			httputil.HandleError(w, "could not decode SSZ envelope: "+err.Error(), http.StatusBadRequest)
			return
		}
	} else {
		var jsonEnvelope structs.SignedExecutionPayloadEnvelopeHeze
		if err := json.Unmarshal(body, &jsonEnvelope); err != nil {
			httputil.HandleError(w, "could not decode JSON envelope: "+err.Error(), http.StatusBadRequest)
			return
		}
		consensus, err := jsonEnvelope.ToConsensus()
		if err != nil {
			httputil.HandleError(w, "invalid signed envelope: "+err.Error(), http.StatusBadRequest)
			return
		}
		signed = consensus
	}
	roSigned, err := consensusblocks.WrappedROSignedExecutionPayloadEnvelopeHeze(signed)
	if err != nil {
		httputil.HandleError(w, "envelope message or payload is nil", http.StatusBadRequest)
		return
	}
	if !s.validateEnvelopeBroadcast(ctx, w, r, roSigned) {
		return
	}
	if err := s.EnvelopePublisher.PublishBareExecutionPayloadEnvelope(ctx, roSigned); err != nil {
		writeEnvelopePublishError(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}
