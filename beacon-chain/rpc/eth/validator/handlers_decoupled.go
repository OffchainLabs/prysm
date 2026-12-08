package validator

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/shared"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

func (s *Server) writeBlockDecoupled(w http.ResponseWriter, block *eth.BeaconBlockDecoupled, payloadValue string, includePayload bool) {
	if payloadValue == "" {
		payloadValue = "0"
	}
	jsonBlock, err := structs.BeaconBlockDecoupledFromConsensus(block)
	if err != nil {
		httputil.HandleError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonBytes, err := json.Marshal(jsonBlock)
	if err != nil {
		httputil.HandleError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if includePayload {
		envelope, kzgProofs, blobs, err := s.PQValidator.ExecutionPayloadContentsPQ(block.Slot)
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		contents, err := structs.BlockContentsDecoupledFromConsensus(block, envelope, kzgProofs, blobs)
		if err != nil {
			httputil.HandleError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonBytes, err = json.Marshal(contents)
		if err != nil {
			httputil.HandleError(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set(api.VersionHeader, version.String(version.Decoupled))
	w.Header().Set(api.ExecutionPayloadValueHeader, payloadValue)
	w.Header().Set(api.ConsensusBlockValueHeader, "0")
	w.Header().Set(api.ExecutionPayloadIncludedHeader, fmt.Sprintf("%v", includePayload))
	httputil.WriteJson(w, &structs.ProduceBlockV4Response{
		Version:                  version.String(version.Decoupled),
		ExecutionPayloadValue:    payloadValue,
		ConsensusBlockValue:      "0",
		ExecutionPayloadIncluded: includePayload,
		Data:                     jsonBytes,
	})
}

func (s *Server) AvailableAttestationData(w http.ResponseWriter, r *http.Request) {
	_, slot, ok := shared.UintFromRoute(w, r, "slot")
	if !ok {
		return
	}
	data, err := s.V1Alpha1Server.AvailableAttestationData(r.Context(), &eth.DecoupledAttestationDataRequest{Slot: primitives.Slot(slot)})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	enc, err := data.MarshalSSZ()
	if err != nil {
		httputil.HandleError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	httputil.WriteSsz(w, enc)
}

func (s *Server) FinalityAttestationData(w http.ResponseWriter, r *http.Request) {
	_, slot, ok := shared.UintFromRoute(w, r, "slot")
	if !ok {
		return
	}
	data, err := s.V1Alpha1Server.FinalityAttestationData(r.Context(), &eth.DecoupledAttestationDataRequest{Slot: primitives.Slot(slot)})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	enc, err := data.MarshalSSZ()
	if err != nil {
		httputil.HandleError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	httputil.WriteSsz(w, enc)
}

func (s *Server) SubmitAvailableAttestation(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httputil.HandleError(w, err.Error(), http.StatusBadRequest)
		return
	}
	msg := &eth.AvailableAttestationMessage{}
	if err := msg.UnmarshalSSZ(body); err != nil {
		httputil.HandleError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := s.V1Alpha1Server.SubmitAvailableAttestation(r.Context(), msg); err != nil {
		writeGRPCError(w, err)
	}
}

func (s *Server) SubmitFinalityAttestation(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httputil.HandleError(w, err.Error(), http.StatusBadRequest)
		return
	}
	msg := &eth.FinalityAttestationMessage{}
	if err := msg.UnmarshalSSZ(body); err != nil {
		httputil.HandleError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := s.V1Alpha1Server.SubmitFinalityAttestation(r.Context(), msg); err != nil {
		writeGRPCError(w, err)
	}
}
