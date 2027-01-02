package beacon

import (
	"context"
	"net/http"
	"slices"

	"github.com/OffchainLabs/prysm/v7/api/server"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	corehelpers "github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	payloadattestation "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attestation"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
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
