package sync

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
)

// validateProposerSlashingPQ validates a PQ proposer slashing for gossip propagation.
// The node must not be syncing and the slashing must already be decoded.
//
// Spec: validate_proposer_slashing_gossip
func (s *Service) validateProposerSlashingPQ(ctx context.Context, slashing *ethpb.ProposerSlashingPQ) (pubsub.ValidationResult, error) {
	if slashing.Header_1 == nil || slashing.Header_1.Header == nil || slashing.Header_2 == nil || slashing.Header_2.Header == nil {
		return pubsub.ValidationReject, errNilMessage
	}
	proposerIndex := slashing.Header_1.Header.ProposerIndex

	// [IGNORE] The proposer slashing is the first valid proposer slashing received for this proposer.
	if s.hasSeenProposerSlashingIndex(proposerIndex) {
		return pubsub.ValidationIgnore, nil
	}

	headState, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil {
		return pubsub.ValidationIgnore, fmt.Errorf("could not get head state: %w", err)
	}

	// [REJECT] The header slots match, the proposer indices match, the headers are different,
	// the proposer index is a valid validator index, the proposer is slashable and the signatures are valid.
	if err := blocks.VerifyProposerSlashingPQ(headState, slashing); err != nil {
		return pubsub.ValidationReject, fmt.Errorf("invalid PQ proposer slashing: %w", err)
	}

	return pubsub.ValidationAccept, nil
}

// proposerSlashingPQSubscriber marks the proposer of a validated PQ proposer slashing as seen
// and adds the slashing to the pool, for a later block to include it.
func (s *Service) proposerSlashingPQSubscriber(ctx context.Context, slashing *ethpb.ProposerSlashingPQ) error {
	if slashing.Header_1 == nil || slashing.Header_1.Header == nil || slashing.Header_2 == nil || slashing.Header_2.Header == nil {
		return nil
	}

	s.setProposerSlashingIndexSeen(slashing.Header_1.Header.ProposerIndex)
	headState, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil {
		return fmt.Errorf("could not get head state: %w", err)
	}

	if err := s.cfg.slashingPool.InsertProposerSlashingPQ(ctx, headState, slashing); err != nil {
		return fmt.Errorf("could not insert PQ proposer slashing into pool: %w", err)
	}

	return nil
}
