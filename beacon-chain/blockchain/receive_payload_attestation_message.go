package blockchain

import (
	"bytes"
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	payloadattestation "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attestation"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// PayloadAttestationReceiver interface defines the methods of chain service for receiving
// validated payload attestation messages.
type PayloadAttestationReceiver interface {
	ReceivePayloadAttestationMessage(context.Context, payloadattestation.Message) error
	PtcLookupState(ctx context.Context, blockRoot [32]byte, blockSlot primitives.Slot) (state.ReadOnlyBeaconState, error)
}

// ReceivePayloadAttestationMessage accepts a payload attestation message and updates the
// forkchoice PTC vote bitvectors for the referenced beacon block.
func (s *Service) ReceivePayloadAttestationMessage(ctx context.Context, a payloadattestation.Message) error {
	if a == nil || a.GetData() == nil {
		return errors.New("nil payload attestation message")
	}
	data := a.GetData()
	root := bytesutil.ToBytes32(data.BeaconBlockRoot)

	st, err := s.PtcLookupState(ctx, root, data.Slot)
	if err != nil {
		return err
	}
	if st == nil {
		return errors.New("unable to find state for payload attestation")
	}
	indices, err := gloas.PayloadCommitteeIndices(ctx, st, data.Slot, a.GetValidatorIndex())
	if err != nil {
		return err
	}
	s.cfg.ForkChoiceStore.Lock()
	defer s.cfg.ForkChoiceStore.Unlock()
	for _, idx := range indices {
		s.cfg.ForkChoiceStore.SetPTCVote(root, idx, data.PayloadPresent, data.BlobDataAvailable)
	}
	return nil
}

func (s *Service) PtcLookupState(ctx context.Context, blockRoot [32]byte, blockSlot primitives.Slot) (state.ReadOnlyBeaconState, error) {
	blockEpoch := slots.ToEpoch(blockSlot)
	headEpoch := slots.ToEpoch(s.HeadSlot())
	headRoot, err := s.HeadRoot(ctx)
	if err != nil {
		return nil, err
	}
	blockDependent, err := s.DependentRootForEpoch(blockRoot, blockEpoch)
	if err != nil {
		return nil, err
	}

	if blockEpoch == headEpoch {
		if bytes.Equal(blockRoot[:], headRoot) {
			return s.HeadStateReadOnly(ctx)
		}
		headDependent, err := s.DependentRootForEpoch(bytesutil.ToBytes32(headRoot), blockEpoch)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(headDependent[:], blockDependent[:]) {
			return s.HeadStateReadOnly(ctx)
		}
	}

	if st := s.cfg.StateGen.StateByRootIfCachedNoCopy(blockRoot); st != nil && slots.ToEpoch(st.Slot()) == blockEpoch {
		return st, nil
	}

	return nil, nil
}
