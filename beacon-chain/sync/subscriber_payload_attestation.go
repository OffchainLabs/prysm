package sync

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	opfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	payloadattestation "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attestation"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"google.golang.org/protobuf/proto"
)

func (s *Service) payloadAttestationSubscriber(ctx context.Context, msg proto.Message) error {
	a, ok := msg.(payloadattestation.Message)
	if !ok {
		return errWrongMessage
	}
	if a.GetData() == nil {
		return errNilMessage
	}
	return s.processPayloadAttestationMessage(ctx, a)
}

func (s *Service) processPayloadAttestationMessage(ctx context.Context, a payloadattestation.Message) error {
	data := a.GetData()
	// The event feed and the pool take BLS messages, and Izar blocks carry no payload attestations.
	bls, isBLS := a.(*eth.PayloadAttestationMessage)
	if isBLS {
		s.cfg.operationNotifier.OperationFeed().Send(&feed.Event{
			Type: opfeed.PayloadAttestationMessageReceived,
			Data: &opfeed.PayloadAttestationMessageReceivedData{
				Message: bls,
			},
		})
	}

	s.payloadAttestationCache.Add(data.Slot, a.GetValidatorIndex())

	st, err := s.cfg.chain.PtcLookupState(ctx, bytesutil.ToBytes32(data.BeaconBlockRoot), data.Slot)
	if err != nil {
		return err
	}
	if st == nil {
		return nil
	}
	if isBLS {
		indices, err := gloas.PayloadCommitteeIndices(ctx, st, data.Slot, bls.ValidatorIndex)
		if err != nil {
			return err
		}
		if err := s.cfg.payloadAttestationPool.InsertPayloadAttestation(bls, indices); err != nil {
			return err
		}
	}

	return s.cfg.chain.ReceivePayloadAttestationMessage(ctx, a)
}
