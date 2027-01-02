package sync

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/pkg/errors"
)

// Spec: validate_proposer_slashing_gossip
func (s *Service) validateProposerSlashingIzar(ctx context.Context, msg *pubsub.Message, slashing *ethpb.ProposerSlashingIzar) (pubsub.ValidationResult, error) {
	if slashing.Header_1 == nil || slashing.Header_1.Header == nil || slashing.Header_2 == nil || slashing.Header_2.Header == nil {
		return pubsub.ValidationReject, errNilMessage
	}
	proposer := slashing.Header_1.Header.ProposerIndex
	if s.hasSeenProposerSlashingIndex(proposer) {
		return pubsub.ValidationIgnore, nil
	}
	headState, err := s.headStateIzar(ctx)
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	rov, err := headState.ValidatorAtIndexReadOnly(proposer)
	if err != nil {
		return pubsub.ValidationReject, err
	}
	if rov.Slashed() {
		return pubsub.ValidationIgnore, fmt.Errorf("proposer is already slashed: %d", proposer)
	}
	if err := blocks.VerifyProposerSlashingIzar(headState, slashing); err != nil {
		return pubsub.ValidationReject, err
	}
	msg.ValidatorData = slashing
	return pubsub.ValidationAccept, nil
}

func (s *Service) proposerSlashingSubscriberIzar(ctx context.Context, slashing *ethpb.ProposerSlashingIzar) error {
	if slashing == nil || slashing.Header_1 == nil || slashing.Header_1.Header == nil || slashing.Header_2 == nil || slashing.Header_2.Header == nil {
		return nil
	}
	s.setProposerSlashingIndexSeen(slashing.Header_1.Header.ProposerIndex)
	headState, err := s.headStateIzar(ctx)
	if err != nil {
		return err
	}
	if err := s.cfg.slashingPool.InsertProposerSlashingIzar(ctx, headState, slashing); err != nil {
		return errors.Wrap(err, "could not insert proposer slashing into pool")
	}
	return nil
}
