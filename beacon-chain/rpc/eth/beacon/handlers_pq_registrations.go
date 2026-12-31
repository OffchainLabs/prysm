package beacon

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/shared"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

func (s *Server) GetValidatorPQRegistrations(w http.ResponseWriter, r *http.Request) {
	ctx, span := trace.StartSpan(r.Context(), "beacon.GetValidatorPQRegistrations")
	defer span.End()

	stateId := r.PathValue("state_id")
	if stateId == "" {
		httputil.HandleError(w, "state_id is required in URL params", http.StatusBadRequest)
		return
	}
	var req structs.GetValidatorPQRegistrationsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httputil.HandleError(w, "Could not decode request body: "+err.Error(), http.StatusBadRequest)
		return
	}
	wanted := make(map[primitives.ValidatorIndex]struct{}, len(req.Ids))
	for _, id := range req.Ids {
		index, err := strconv.ParseUint(id, 10, 64)
		if err != nil {
			httputil.HandleError(w, "Invalid validator index "+id, http.StatusBadRequest)
			return
		}
		wanted[primitives.ValidatorIndex(index)] = struct{}{}
	}

	st, err := s.Stater.State(ctx, []byte(stateId))
	if err != nil {
		shared.WriteStateFetchError(w, err)
		return
	}
	isOptimistic, err := helpers.IsOptimistic(ctx, []byte(stateId), s.OptimisticModeFetcher, s.Stater, s.ChainInfoFetcher, s.BeaconDB)
	if err != nil {
		helpers.HandleIsOptimisticError(w, err)
		return
	}
	blockRoot, err := helpers.BlockRootFromState(ctx, st)
	if err != nil {
		httputil.HandleError(w, "Could not calculate block root: "+err.Error(), http.StatusInternalServerError)
		return
	}

	data := make([]*structs.ValidatorPQRegistrationInfo, 0, len(wanted))
	// Registrations only exist in a Heze state, the PQ upgrade consumes them.
	if st.Version() == version.Heze {
		registrations, err := st.ValidatorPQRegistrations()
		if err != nil {
			httputil.HandleError(w, "Could not get PQ registrations: "+err.Error(), http.StatusInternalServerError)
			return
		}
		for _, registration := range registrations {
			if _, ok := wanted[registration.ValidatorIndex]; !ok || registration.TargetIndex != registration.ValidatorIndex {
				continue
			}
			val, err := st.ValidatorAtIndexReadOnly(registration.ValidatorIndex)
			if err != nil {
				httputil.HandleError(w, "Could not get validator: "+err.Error(), http.StatusInternalServerError)
				return
			}
			pubkey := val.PublicKey()
			data = append(data, &structs.ValidatorPQRegistrationInfo{
				ValidatorIndex:  strconv.FormatUint(uint64(registration.ValidatorIndex), 10),
				ValidatorPubkey: hexutil.Encode(pubkey[:]),
				SourceAddress:   hexutil.Encode(val.GetWithdrawalCredentials()[12:]),
				PqData:          hexutil.Encode(registration.PqData),
			})
		}
	}

	httputil.WriteJson(w, &structs.GetValidatorPQRegistrationsResponse{
		ExecutionOptimistic: isOptimistic,
		Finalized:           s.FinalizationFetcher.IsFinalized(ctx, blockRoot),
		Data:                data,
	})
}
