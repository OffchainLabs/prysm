package beacon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/shared"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/consensus-types/validator"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
)

// GetValidators returns filterable list of validators with their balance, status and index.
func (s *Server) GetValidators(w http.ResponseWriter, r *http.Request) {
	ctx, span := trace.StartSpan(r.Context(), "beacon.GetValidators")
	defer span.End()

	stateId := r.PathValue("state_id")
	if stateId == "" {
		httputil.HandleError(w, "state_id is required in URL params", http.StatusBadRequest)
		return
	}
	st, err := s.validatorState(ctx, stateId)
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
	isFinalized := s.FinalizationFetcher.IsFinalized(ctx, blockRoot)

	var req structs.GetValidatorsRequest
	if r.Method == http.MethodPost {
		err = json.NewDecoder(r.Body).Decode(&req)
		switch {
		case errors.Is(err, io.EOF):
			httputil.HandleError(w, "No data submitted", http.StatusBadRequest)
			return
		case err != nil:
			httputil.HandleError(w, "Could not decode request body: "+err.Error(), http.StatusBadRequest)
			return
		}
	}

	var statuses []string
	var rawIds []string
	if r.Method == http.MethodGet {
		rawIds = r.URL.Query()["id"]
		statuses = r.URL.Query()["status"]
	} else {
		rawIds = req.Ids
		statuses = req.Statuses
	}
	for i, ss := range statuses {
		statuses[i] = strings.ToLower(ss)
	}

	ids, ok := decodeIds(w, st, rawIds, true /* ignore unknown */)
	if !ok {
		return
	}
	// return no data if all IDs are ignored
	if len(rawIds) > 0 && len(ids) == 0 {
		resp := &structs.GetValidatorsResponse{
			Data:                []*structs.ValidatorContainer{},
			ExecutionOptimistic: isOptimistic,
			Finalized:           isFinalized,
		}
		httputil.WriteJson(w, resp)
		return
	}

	readOnlyVals, count := valsFromIds(st, ids)
	epoch := slots.ToEpoch(st.Slot())
	balanceAt := st.BalanceAtIndex
	if len(ids) == 0 {
		// The all-validators iterator holds the state read lock, so read balances before iterating.
		balances := st.Balances()
		balanceAt = func(idx primitives.ValidatorIndex) (uint64, error) { return balances[idx], nil }
	}

	// Exit early if no matching validators were found or we don't want to further filter validators by status.
	if count == 0 || len(statuses) == 0 {
		containers := make([]*structs.ValidatorContainer, 0, count)
		for id, val := range readOnlyVals {
			balance, err := balanceAt(id)
			if err != nil {
				httputil.HandleError(w, "Could not get validator balance: "+err.Error(), http.StatusInternalServerError)
				return
			}
			valStatus, err := helpers.ValidatorSubStatus(val, balance, epoch)
			if err != nil {
				httputil.HandleError(w, "Could not get validator status: "+err.Error(), http.StatusInternalServerError)
				return
			}
			c := valContainerFromReadOnlyVal(val, id, balance, valStatus)
			setValidatorPQFields(st, c, id)
			containers = append(containers, c)
		}
		resp := &structs.GetValidatorsResponse{
			Data:                containers,
			ExecutionOptimistic: isOptimistic,
			Finalized:           isFinalized,
		}
		httputil.WriteJson(w, resp)
		return
	}

	filteredStatuses := make(map[validator.Status]bool, len(statuses))
	for _, ss := range statuses {
		ok, vs := validator.StatusFromString(ss)
		if !ok {
			httputil.HandleError(w, "Invalid status "+ss, http.StatusBadRequest)
			return
		}
		filteredStatuses[vs] = true
	}
	valContainers := make([]*structs.ValidatorContainer, 0, count)
	for id, val := range readOnlyVals {
		balance, err := balanceAt(id)
		if err != nil {
			httputil.HandleError(w, "Could not get validator balance: "+err.Error(), http.StatusInternalServerError)
			return
		}
		valStatus, err := helpers.ValidatorStatus(val, balance, epoch)
		if err != nil {
			httputil.HandleError(w, "Could not get validator status: "+err.Error(), http.StatusInternalServerError)
			return
		}
		valSubStatus, err := helpers.ValidatorSubStatus(val, balance, epoch)
		if err != nil {
			httputil.HandleError(w, "Could not get validator status: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if filteredStatuses[valStatus] || filteredStatuses[valSubStatus] {
			c := valContainerFromReadOnlyVal(val, id, balance, valSubStatus)
			setValidatorPQFields(st, c, id)
			valContainers = append(valContainers, c)
		}
	}

	resp := &structs.GetValidatorsResponse{
		Data:                valContainers,
		ExecutionOptimistic: isOptimistic,
		Finalized:           isFinalized,
	}
	httputil.WriteJson(w, resp)
}

// GetValidator returns a validator specified by state and id or public key along with status and balance.
func (s *Server) GetValidator(w http.ResponseWriter, r *http.Request) {
	ctx, span := trace.StartSpan(r.Context(), "beacon.GetValidator")
	defer span.End()

	stateId := r.PathValue("state_id")
	if stateId == "" {
		httputil.HandleError(w, "state_id is required in URL params", http.StatusBadRequest)
		return
	}
	valId := r.PathValue("validator_id")
	if valId == "" {
		httputil.HandleError(w, "validator_id is required in URL params", http.StatusBadRequest)
		return
	}

	st, err := s.validatorState(ctx, stateId)
	if err != nil {
		shared.WriteStateFetchError(w, err)
		return
	}
	ids, ok := decodeIds(w, st, []string{valId}, false /* ignore unknown */)
	if !ok {
		return
	}
	if len(ids) == 0 {
		httputil.HandleError(w, "No validator returned for the given ID", http.StatusInternalServerError)
		return
	}
	valIdx := ids[0]
	roVal, err := st.ValidatorAtIndexReadOnly(valIdx)
	if err != nil {
		httputil.HandleError(w, fmt.Sprintf("Could not get validator at index %d: %s", valIdx, err.Error()), http.StatusInternalServerError)
		return
	}
	bal, err := st.BalanceAtIndex(valIdx)
	if err != nil {
		httputil.HandleError(w, "Could not get validator balance: "+err.Error(), http.StatusInternalServerError)
		return
	}
	valSubStatus, err := helpers.ValidatorSubStatus(roVal, bal, slots.ToEpoch(st.Slot()))
	if err != nil {
		httputil.HandleError(w, "Could not get validator status: "+err.Error(), http.StatusInternalServerError)
		return
	}
	container := valContainerFromReadOnlyVal(roVal, valIdx, bal, valSubStatus)
	setValidatorPQFields(st, container, valIdx)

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
	isFinalized := s.FinalizationFetcher.IsFinalized(ctx, blockRoot)

	resp := &structs.GetValidatorResponse{
		Data:                container,
		ExecutionOptimistic: isOptimistic,
		Finalized:           isFinalized,
	}
	httputil.WriteJson(w, resp)
}

// GetValidatorBalances returns a filterable list of validator balances.
func (s *Server) GetValidatorBalances(w http.ResponseWriter, r *http.Request) {
	ctx, span := trace.StartSpan(r.Context(), "beacon.GetValidatorBalances")
	defer span.End()

	stateId := r.PathValue("state_id")
	if stateId == "" {
		httputil.HandleError(w, "state_id is required in URL params", http.StatusBadRequest)
		return
	}
	st, err := s.validatorState(ctx, stateId)
	if err != nil {
		shared.WriteStateFetchError(w, err)
		return
	}

	var rawIds []string
	if r.Method == http.MethodGet {
		rawIds = r.URL.Query()["id"]
	} else {
		err = json.NewDecoder(r.Body).Decode(&rawIds)
		if err != nil && !errors.Is(err, io.EOF) {
			httputil.HandleError(w, "Could not decode request body: "+err.Error(), http.StatusBadRequest)
			return
		}
	}

	ids, ok := decodeIds(w, st, rawIds, true /* ignore unknown */)
	if !ok {
		return
	}

	if httputil.RespondWithSsz(r) {
		s.getValidatorBalancesSSZ(w, st, rawIds, ids)
	} else {
		s.getValidatorBalancesJSON(ctx, w, st, stateId, rawIds, ids)
	}
}

func (s *Server) getValidatorBalancesSSZ(w http.ResponseWriter, st state.BeaconState, rawIds []string, ids []primitives.ValidatorIndex) {
	// return no data if all IDs are ignored
	if len(rawIds) > 0 && len(ids) == 0 {
		httputil.WriteSsz(w, []byte{})
		return
	}

	bals := st.Balances()
	var balances []*eth.ValidatorBalance
	if len(ids) == 0 {
		balances = make([]*eth.ValidatorBalance, len(bals))
		for i, b := range bals {
			balances[i] = &eth.ValidatorBalance{
				Index:   primitives.ValidatorIndex(i),
				Balance: b,
			}
		}
	} else {
		balances = make([]*eth.ValidatorBalance, len(ids))
		for i, id := range ids {
			balances[i] = &eth.ValidatorBalance{
				Index:   id,
				Balance: bals[id],
			}
		}
	}

	resp, err := serializeItems(balances)
	if err != nil {
		httputil.HandleError(w, "Could not marshal validator balances to SSZ: "+err.Error(), http.StatusInternalServerError)
		return
	}
	httputil.WriteSsz(w, resp)
}

func (s *Server) getValidatorBalancesJSON(
	ctx context.Context,
	w http.ResponseWriter,
	st state.BeaconState,
	stateId string,
	rawIds []string,
	ids []primitives.ValidatorIndex,
) {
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
	isFinalized := s.FinalizationFetcher.IsFinalized(ctx, blockRoot)

	// return no data if all IDs are ignored
	if len(rawIds) > 0 && len(ids) == 0 {
		resp := &structs.GetValidatorBalancesResponse{
			Data:                []*structs.ValidatorBalance{},
			ExecutionOptimistic: isOptimistic,
			Finalized:           isFinalized,
		}
		httputil.WriteJson(w, resp)
		return
	}

	bals := st.Balances()
	var valBalances []*structs.ValidatorBalance
	if len(ids) == 0 {
		valBalances = make([]*structs.ValidatorBalance, len(bals))
		for i, b := range bals {
			valBalances[i] = &structs.ValidatorBalance{
				Index:   strconv.FormatUint(uint64(i), 10),
				Balance: strconv.FormatUint(b, 10),
			}
		}
	} else {
		valBalances = make([]*structs.ValidatorBalance, len(ids))
		for i, id := range ids {
			valBalances[i] = &structs.ValidatorBalance{
				Index:   strconv.FormatUint(uint64(id), 10),
				Balance: strconv.FormatUint(bals[id], 10),
			}
		}
	}

	resp := &structs.GetValidatorBalancesResponse{
		Data:                valBalances,
		ExecutionOptimistic: isOptimistic,
		Finalized:           isFinalized,
	}
	httputil.WriteJson(w, resp)
}

// GetValidatorIdentities returns a filterable list of validators identities.
func (s *Server) GetValidatorIdentities(w http.ResponseWriter, r *http.Request) {
	ctx, span := trace.StartSpan(r.Context(), "beacon.GetValidatorIdentities")
	defer span.End()

	stateId := r.PathValue("state_id")
	if stateId == "" {
		httputil.HandleError(w, "state_id is required in URL params", http.StatusBadRequest)
		return
	}
	st, err := s.validatorState(ctx, stateId)
	if err != nil {
		shared.WriteStateFetchError(w, err)
		return
	}

	var rawIds []string
	err = json.NewDecoder(r.Body).Decode(&rawIds)
	if err != nil && !errors.Is(err, io.EOF) {
		httputil.HandleError(w, "Could not decode request body: "+err.Error(), http.StatusBadRequest)
		return
	}

	ids, ok := decodeIds(w, st, rawIds, true /* ignore unknown */)
	if !ok {
		return
	}

	if httputil.RespondWithSsz(r) {
		s.getValidatorIdentitiesSSZ(w, st, rawIds, ids)
	} else {
		s.getValidatorIdentitiesJSON(r.Context(), w, st, stateId, rawIds, ids)
	}
}

func (s *Server) getValidatorIdentitiesSSZ(w http.ResponseWriter, st state.BeaconState, rawIds []string, ids []primitives.ValidatorIndex) {
	// return no data if all IDs are ignored
	if len(rawIds) > 0 && len(ids) == 0 {
		httputil.WriteSsz(w, []byte{})
		return
	}

	var identities []*eth.ValidatorIdentity
	if len(ids) == 0 {
		identities = make([]*eth.ValidatorIdentity, 0, st.NumValidators())
		for i, v := range st.ValidatorsReadOnlySeq() {
			pubkey := v.PublicKey()
			identities = append(identities, &eth.ValidatorIdentity{
				Index:           i,
				Pubkey:          pubkey[:],
				ActivationEpoch: v.ActivationEpoch(),
			})
		}
	} else {
		identities = make([]*eth.ValidatorIdentity, len(ids))
		for i, id := range ids {
			v, err := st.ValidatorAtIndexReadOnly(id)
			if err != nil {
				httputil.HandleError(w, fmt.Sprintf("Could not get validator at index %d: %s", id, err.Error()), http.StatusInternalServerError)
				return
			}
			pubkey := v.PublicKey()
			identities[i] = &eth.ValidatorIdentity{
				Index:           id,
				Pubkey:          pubkey[:],
				ActivationEpoch: v.ActivationEpoch(),
			}
		}
	}

	sszLen := (&eth.ValidatorIdentity{}).SizeSSZ()
	resp := make([]byte, len(identities)*sszLen)
	for i, vi := range identities {
		ssz, err := vi.MarshalSSZ()
		if err != nil {
			httputil.HandleError(w, "Could not marshal validator identity to SSZ: "+err.Error(), http.StatusInternalServerError)
			return
		}
		copy(resp[i*sszLen:(i+1)*sszLen], ssz)
	}
	httputil.WriteSsz(w, resp)
}

func (s *Server) getValidatorIdentitiesJSON(
	ctx context.Context,
	w http.ResponseWriter,
	st state.BeaconState,
	stateId string,
	rawIds []string,
	ids []primitives.ValidatorIndex,
) {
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
	isFinalized := s.FinalizationFetcher.IsFinalized(ctx, blockRoot)

	// return no data if all IDs are ignored
	if len(rawIds) > 0 && len(ids) == 0 {
		resp := &structs.GetValidatorIdentitiesResponse{
			Data:                []*structs.ValidatorIdentity{},
			ExecutionOptimistic: isOptimistic,
			Finalized:           isFinalized,
		}
		httputil.WriteJson(w, resp)
		return
	}

	var identities []*structs.ValidatorIdentity
	if len(ids) == 0 {
		identities = make([]*structs.ValidatorIdentity, 0, st.NumValidators())
		for i, v := range st.ValidatorsReadOnlySeq() {
			pubkey := v.PublicKey()
			identities = append(identities, &structs.ValidatorIdentity{
				Index:           strconv.FormatUint(uint64(i), 10),
				Pubkey:          hexutil.Encode(pubkey[:]),
				ActivationEpoch: strconv.FormatUint(uint64(v.ActivationEpoch()), 10),
			})
		}
	} else {
		identities = make([]*structs.ValidatorIdentity, len(ids))
		for i, id := range ids {
			v, err := st.ValidatorAtIndexReadOnly(id)
			if err != nil {
				httputil.HandleError(w, fmt.Sprintf("Could not get validator at index %d: %s", id, err.Error()), http.StatusInternalServerError)
				return
			}
			pubkey := v.PublicKey()
			identities[i] = &structs.ValidatorIdentity{
				Index:           strconv.FormatUint(uint64(id), 10),
				Pubkey:          hexutil.Encode(pubkey[:]),
				ActivationEpoch: strconv.FormatUint(uint64(v.ActivationEpoch()), 10),
			}
		}
	}

	resp := &structs.GetValidatorIdentitiesResponse{
		Data:                identities,
		ExecutionOptimistic: isOptimistic,
		Finalized:           isFinalized,
	}
	httputil.WriteJson(w, resp)
}

// The head state stays Heze until the first PQ block, while validator clients already look up XMSS keys.
func (s *Server) validatorState(ctx context.Context, stateId string) (state.BeaconState, error) {
	st, err := s.Stater.State(ctx, []byte(stateId))
	if err != nil {
		return nil, err
	}
	cfg := params.BeaconConfig()
	// A validator client whose clock runs slightly ahead asks at the first PQ slot before this node gets there.
	currentEpoch := slots.ToEpoch(slots.At(s.TimeFetcher.GenesisTime(), time.Now().Add(cfg.MaximumGossipClockDisparityDuration())))
	if stateId != "head" || st.Version() >= version.PQ || currentEpoch < cfg.PQForkEpoch {
		return st, nil
	}
	return s.Stater.StateByEpoch(ctx, currentEpoch)
}

// decodeIds takes in a list of validator ID strings (as either a pubkey or a validator index)
// and returns the corresponding validator indices. It can be configured to ignore well-formed but unknown indices.
func decodeIds(w http.ResponseWriter, st state.BeaconState, rawIds []string, ignoreUnknown bool) ([]primitives.ValidatorIndex, bool) {
	ids := make([]primitives.ValidatorIndex, 0, len(rawIds))
	numVals := uint64(st.NumValidators())
	for _, rawId := range rawIds {
		pubkey, err := hexutil.Decode(rawId)
		if err == nil {
			if st.Version() >= version.PQ && len(pubkey) == fieldparams.XMSSPubkeyLength {
				pubkey = append(make([]byte, stateutil.XMSSPubkeyPrefixLength), pubkey...)
			}
			if len(pubkey) != fieldparams.BLSPubkeyLength {
				httputil.HandleError(w, fmt.Sprintf("Pubkey length is %d instead of %d", len(pubkey), fieldparams.BLSPubkeyLength), http.StatusBadRequest)
				return nil, false
			}
			valIndex, ok := st.ValidatorIndexByPubkey(bytesutil.ToBytes48(pubkey))
			if !ok {
				if ignoreUnknown {
					continue
				}
				httputil.HandleError(w, fmt.Sprintf("Unknown validator: %s", hexutil.Encode(pubkey)), http.StatusNotFound)
				return nil, false
			}
			ids = append(ids, valIndex)
			continue
		}

		index, err := strconv.ParseUint(rawId, 10, 64)
		if err != nil {
			httputil.HandleError(w, fmt.Sprintf("Invalid validator index %s", rawId), http.StatusBadRequest)
			return nil, false
		}
		if index >= numVals {
			if ignoreUnknown {
				continue
			}
			httputil.HandleError(w, fmt.Sprintf("Invalid validator index %d", index), http.StatusBadRequest)
			return nil, false
		}
		ids = append(ids, primitives.ValidatorIndex(index))
	}
	return ids, true
}

// valsFromIds returns an iterator over (validator index, read-only validator) pairs for the
// supplied IDs. If ids is empty, the iterator covers every validator in the state. The returned
// count is the number of pairs the iterator will yield. Indices in ids are assumed to be valid
// (decodeIds enforces this); a lookup failure during iteration terminates the sequence early.
func valsFromIds(st state.BeaconState, ids []primitives.ValidatorIndex) (iter.Seq2[primitives.ValidatorIndex, state.ReadOnlyValidator], int) {
	if len(ids) == 0 {
		return st.ValidatorsReadOnlySeq(), st.NumValidators()
	}

	seq := func(yield func(primitives.ValidatorIndex, state.ReadOnlyValidator) bool) {
		for _, id := range ids {
			val, err := st.ValidatorAtIndexReadOnly(id)
			if err != nil {
				return
			}

			if !yield(id, val) {
				return
			}
		}
	}

	return seq, len(ids)
}

func valContainerFromReadOnlyVal(
	val state.ReadOnlyValidator,
	id primitives.ValidatorIndex,
	bal uint64,
	valStatus validator.Status,
) *structs.ValidatorContainer {
	pubkey := val.PublicKey()
	return &structs.ValidatorContainer{
		Index:   strconv.FormatUint(uint64(id), 10),
		Balance: strconv.FormatUint(bal, 10),
		Status:  valStatus.String(),
		Validator: &structs.Validator{
			Pubkey:                     hexutil.Encode(pubkey[:]),
			WithdrawalCredentials:      hexutil.Encode(val.GetWithdrawalCredentials()),
			EffectiveBalance:           strconv.FormatUint(val.EffectiveBalance(), 10),
			Slashed:                    val.Slashed(),
			ActivationEligibilityEpoch: strconv.FormatUint(uint64(val.ActivationEligibilityEpoch()), 10),
			ActivationEpoch:            strconv.FormatUint(uint64(val.ActivationEpoch()), 10),
			ExitEpoch:                  strconv.FormatUint(uint64(val.ExitEpoch()), 10),
			WithdrawableEpoch:          strconv.FormatUint(uint64(val.WithdrawableEpoch()), 10),
		},
	}
}
