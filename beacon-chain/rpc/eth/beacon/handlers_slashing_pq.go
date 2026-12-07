package beacon

import (
	"context"
	"net/http"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
)

// submitProposerSlashingPQ verifies a proposer slashing whose headers are signed with leanXMSS,
// adds it to the pool and broadcasts it. `headState` must be a PQ state.
func (s *Server) submitProposerSlashingPQ(ctx context.Context, w http.ResponseWriter, req *structs.ProposerSlashing, headState state.BeaconState) {
	slashing, err := req.ToConsensusPQ()
	if err != nil {
		httputil.HandleError(w, "Could not convert request slashing to consensus slashing: "+err.Error(), http.StatusBadRequest)
		return
	}

	headState, err = transition.ProcessSlotsIfPossible(ctx, headState, slashing.Header_1.Header.Slot)
	if err != nil {
		httputil.HandleError(w, "Could not process slots: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if err := blocks.VerifyProposerSlashingPQ(headState, slashing); err != nil {
		httputil.HandleError(w, "Invalid proposer slashing: "+err.Error(), http.StatusBadRequest)
		return
	}

	if err := s.SlashingsPool.InsertProposerSlashingPQ(ctx, headState, slashing); err != nil {
		httputil.HandleError(w, "Could not insert proposer slashing into pool: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if features.Get().DisableBroadcastSlashings {
		return
	}

	if err := s.Broadcaster.Broadcast(ctx, slashing); err != nil {
		httputil.HandleError(w, "Could not broadcast slashing object: "+err.Error(), http.StatusInternalServerError)
		return
	}
}
