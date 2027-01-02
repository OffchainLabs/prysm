package beacon

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/OffchainLabs/prysm/v7/api/server"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	corehelpers "github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	payloadattestation "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attestation"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/consensus-types/validator"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

func decodeIzarSSZ(body []byte) (*eth.GenericSignedBeaconBlock, error) {
	izarBlock := &eth.SignedBeaconBlockIzar{}
	if err := izarBlock.UnmarshalSSZ(body); err != nil {
		return nil, decodingError(version.String(version.Izar), err)
	}
	return &eth.GenericSignedBeaconBlock{
		Block: &eth.GenericSignedBeaconBlock_Izar{Izar: izarBlock},
	}, nil
}

func decodeIzarJSON(body []byte) (*eth.GenericSignedBeaconBlock, error) {
	return decodeGenericJSON[*structs.SignedBeaconBlockIzar](body, version.String(version.Izar))
}

// Spec: validate_beacon_attestation_gossip, the conditions an attestation of a local validator can fail.
func (s *Server) attestationSubnetIzar(ctx context.Context, att *eth.SingleAttestationIzar) (uint64, error) {
	data := att.Data
	if slots.ToEpoch(data.Slot) != data.Target.Epoch {
		return 0, errors.New("attestation slot does not match the target epoch")
	}
	if data.CommitteeIndex > 1 {
		return 0, errors.New("attestation data index must be 0 or 1")
	}
	if data.CommitteeIndex != 0 {
		blockSlot, err := s.ForkchoiceFetcher.RecentBlockSlot(bytesutil.ToBytes32(data.BeaconBlockRoot))
		if err != nil {
			return 0, errors.Wrap(err, "could not determine block slot")
		}
		if blockSlot == data.Slot {
			return 0, errors.New("same slot attestations must use index 0")
		}
	}
	targetState, err := s.AttestationStateFetcher.AttestationTargetState(ctx, data.Target)
	if err != nil {
		return 0, errors.Wrap(err, "could not get target state")
	}
	committee, err := corehelpers.BeaconCommitteeFromState(ctx, targetState, data.Slot, att.CommitteeId)
	if err != nil {
		return 0, errors.Wrap(err, "could not get committee")
	}
	if !slices.Contains(committee, att.AttesterIndex) {
		return 0, errors.New("attester is not a member of the committee")
	}
	if err := izar.VerifySingleAttestationSignature(targetState, att); err != nil {
		return 0, errors.Wrap(err, "incorrect attestation signature")
	}
	count, err := corehelpers.ActiveValidatorCount(ctx, targetState, data.Target.Epoch)
	if err != nil {
		return 0, errors.Wrap(err, "could not get active validator count")
	}
	return corehelpers.ComputeSubnetFromCommitteeAndSlot(count, att.CommitteeId, data.Slot), nil
}

func (s *Server) handleAttestationsIzar(ctx context.Context, atts []*eth.SingleAttestationIzar) (attFailures, failedBroadcasts []*server.IndexedError) {
	for i, att := range atts {
		if att == nil {
			continue
		}
		subnet, err := s.attestationSubnetIzar(ctx, att)
		if err != nil {
			attFailures = append(attFailures, &server.IndexedError{Index: i, Message: err.Error()})
			continue
		}
		s.IzarAttestationsPool.Save(att)
		if err := s.Broadcaster.BroadcastAttestation(ctx, subnet, att); err != nil {
			failedBroadcasts = append(failedBroadcasts, &server.IndexedError{
				Index:   i,
				Message: server.NewBroadcastFailedError("SingleAttestation", err).Error(),
			})
		}
	}
	return attFailures, failedBroadcasts
}

func (s *Server) submitPayloadAttestationsIzar(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	var (
		msgs     []*eth.PayloadAttestationMessageIzar
		failures []*server.IndexedError
		err      error
	)
	if httputil.IsRequestSsz(r) {
		msgs, failures, err = server.DecodeSSZList[eth.PayloadAttestationMessageIzar](r.Body)
	} else {
		msgs, failures, err = server.DecodeJSONList(r.Body, (*structs.PayloadAttestationMessage).ToConsensusIzar)
	}
	if err != nil {
		writeDecodeError(w, err)
		return
	}
	if len(msgs) == 0 && len(failures) == 0 {
		httputil.HandleError(w, "No data submitted", http.StatusBadRequest)
		return
	}
	currentSlot := s.TimeFetcher.CurrentSlot()
	for i, msg := range msgs {
		if msg == nil {
			continue
		}
		if err := s.submitPayloadAttestationIzar(ctx, msg, currentSlot); err != nil {
			failures = append(failures, &server.IndexedError{Index: i, Message: err.Error()})
		}
	}
	if len(failures) > 0 {
		httputil.WriteError(w, &server.IndexedErrorContainer{
			Code:     http.StatusBadRequest,
			Message:  server.ErrIndexedValidationFail,
			Failures: failures,
		})
	}
}

// An Izar block carries no payload attestations, so a message goes to gossip and fork choice and skips the pool.
func (s *Server) submitPayloadAttestationIzar(ctx context.Context, msg *eth.PayloadAttestationMessageIzar, currentSlot primitives.Slot) error {
	pa, err := payloadattestation.NewReadOnlyIzar(msg)
	if err != nil {
		return err
	}
	if pa.Slot() != currentSlot {
		return errors.Errorf("payload attestation slot %d does not match current slot %d", pa.Slot(), currentSlot)
	}
	st, err := s.PayloadAttestationReceiver.PtcLookupState(ctx, pa.BeaconBlockRoot(), pa.Slot())
	if err != nil {
		return errors.Wrap(err, "could not find state for payload attestation")
	}
	if st == nil {
		return errors.New("could not find state for payload attestation")
	}
	if _, err := gloas.PayloadCommitteeIndices(ctx, st, pa.Slot(), pa.ValidatorIndex()); err != nil {
		return errors.Wrap(err, "could not determine PTC committee index")
	}
	if err := izar.VerifyPayloadAttestationMessageSignature(st, pa); err != nil {
		return errors.Wrap(err, "incorrect payload attestation signature")
	}
	if err := s.Broadcaster.Broadcast(ctx, msg); err != nil {
		return errors.Wrap(err, "could not broadcast payload attestation")
	}
	// Self-published gossip is not looped back, so apply the PTC vote to fork choice here.
	return errors.Wrap(s.PayloadAttestationReceiver.ReceivePayloadAttestationMessage(ctx, msg), "could not process payload attestation")
}

// Spec: upgrade_to_izar swaps in the XMSS keys, and the head state stays before it until the first Izar block.
func (s *Server) validatorState(ctx context.Context, stateId string) (state.BeaconState, error) {
	st, err := s.Stater.State(ctx, []byte(stateId))
	if err != nil {
		return nil, err
	}
	fork := params.BeaconConfig().IzarForkEpoch
	if stateId != "head" || st.Version() >= version.Izar || slots.ToEpoch(st.Slot())+1 < fork {
		return st, nil
	}
	currentEpoch := slots.ToEpoch(s.TimeFetcher.CurrentSlot())
	if currentEpoch < fork {
		return st, nil
	}
	return s.Stater.StateByEpoch(ctx, currentEpoch)
}

func valContainerIzar(val state.ReadOnlyValidator, id primitives.ValidatorIndex, balance uint64, status validator.Status) (*structs.ValidatorContainerIzar, error) {
	izarVal, ok := val.(state.ReadOnlyValidatorIzar)
	if !ok {
		return nil, errors.Errorf("validator %d of type %T is not an Izar validator", id, val)
	}
	return &structs.ValidatorContainerIzar{
		Index:     strconv.FormatUint(uint64(id), 10),
		Balance:   strconv.FormatUint(balance, 10),
		Status:    status.String(),
		Validator: structs.ValidatorIzarFromConsensus(izarVal.CopyIzar()),
	}, nil
}

func (s *Server) writeValidatorsIzar(w http.ResponseWriter, st state.BeaconState, ids []primitives.ValidatorIndex, statuses []string, isOptimistic, isFinalized bool) {
	filter := make(map[validator.Status]bool, len(statuses))
	for _, ss := range statuses {
		ok, vs := validator.StatusFromString(ss)
		if !ok {
			httputil.HandleError(w, "Invalid status "+ss, http.StatusBadRequest)
			return
		}
		filter[vs] = true
	}
	readOnlyVals, count := valsFromIds(st, ids)
	epoch := slots.ToEpoch(st.Slot())
	balanceAt := st.BalanceAtIndex
	if len(ids) == 0 {
		// The iterator over every validator holds the state read lock.
		balances := st.Balances()
		balanceAt = func(idx primitives.ValidatorIndex) (uint64, error) { return balances[idx], nil }
	}
	containers := make([]*structs.ValidatorContainerIzar, 0, count)
	for id, val := range readOnlyVals {
		balance, err := balanceAt(id)
		if err != nil {
			httputil.HandleError(w, "Could not get validator balance: "+err.Error(), http.StatusInternalServerError)
			return
		}
		subStatus, err := helpers.ValidatorSubStatus(val, balance, epoch)
		if err != nil {
			httputil.HandleError(w, "Could not get validator status: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if len(filter) > 0 && !filter[subStatus] {
			status, err := helpers.ValidatorStatus(val, balance, epoch)
			if err != nil {
				httputil.HandleError(w, "Could not get validator status: "+err.Error(), http.StatusInternalServerError)
				return
			}
			if !filter[status] {
				continue
			}
		}
		container, err := valContainerIzar(val, id, balance, subStatus)
		if err != nil {
			httputil.HandleError(w, "Could not get validator: "+err.Error(), http.StatusInternalServerError)
			return
		}
		containers = append(containers, container)
	}
	httputil.WriteJson(w, &structs.GetValidatorsResponseIzar{
		Data:                containers,
		ExecutionOptimistic: isOptimistic,
		Finalized:           isFinalized,
	})
}
