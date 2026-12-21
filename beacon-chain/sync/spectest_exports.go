package sync

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
	"google.golang.org/protobuf/proto"
)

// SetGossipClock sets the clock and verifiers that Start sets, for the consensus spec gossip tests.
func (s *Service) SetGossipClock(clock *startup.Clock, ini *verification.Initializer) {
	s.cfg.clock = clock
	s.newBlobVerifier = newBlobVerifierFromInitializer(ini)
	s.newColumnsVerifier = newDataColumnsVerifierFromInitializer(ini)
	s.newPayloadAttestationVerifier = newPayloadAttestationMessageFromInitializer(ini)
	s.newSignedProposerPreferencesVerifier = newSignedProposerPreferencesVerifierFromInitializer(ini)
	s.newExecutionPayloadBidVerifier = newExecutionPayloadBidVerifierFromInitializer(ini)
	s.newExecutionPayloadEnvelopeVerifier = newPayloadVerifierFromInitializer(ini)
}

// RunSignatureVerifier verifies each signature set of the gossip validators, unbatched and without a timer, until ctx is done.
func (s *Service) RunSignatureVerifier(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case sig := <-s.signatureChan:
			verifyBatch([]*signatureVerifier{sig})
		}
	}
}

// SetBadBlock records root as a block that failed validation.
func (s *Service) SetBadBlock(ctx context.Context, root [32]byte) {
	s.setBadBlock(ctx, root)
}

// SetBadPayload records root as a block whose execution payload failed validation.
func (s *Service) SetBadPayload(ctx context.Context, root [32]byte) {
	s.setBadPayload(ctx, root)
}

// QueuePendingBlock adds a block to the pending queue, as if it was seen but not yet imported.
func (s *Service) QueuePendingBlock(b interfaces.ReadOnlySignedBeaconBlock, root [32]byte) error {
	s.pendingQueueLock.Lock()
	defer s.pendingQueueLock.Unlock()

	err := s.insertBlockToPendingQueue(b.Block().Slot(), b, root)
	if err != nil {
		return fmt.Errorf("insert block to pending queue: %w", err)
	}
	return nil
}

// ValidateGossip runs the validator of the gossip topic name on msg, then records an accepted message as its subscriber does.
func (s *Service) ValidateGossip(ctx context.Context, name string, msg *pubsub.Message) (pubsub.ValidationResult, error) {
	validate, handle, err := s.gossipHandlers(name)
	if err != nil {
		return pubsub.ValidationIgnore, fmt.Errorf("gossip handler not found: %s", name)
	}
	res, err := validate(ctx, peer.ID("spectest"), msg)
	if res != pubsub.ValidationAccept {
		return res, fmt.Errorf("ignored/rejected validation: %w", err)
	}
	if m, ok := msg.ValidatorData.(proto.Message); ok {
		if err := handle(ctx, m); err != nil {
			return res, fmt.Errorf("subscriber: %w", err)
		}
	}
	return res, nil
}

func (s *Service) gossipHandlers(name string) (wrappedVal, subHandler, error) {
	switch name {
	case p2p.GossipBlockMessage:
		// The subscriber imports the block. The spec only records it as seen.
		return s.validateBeaconBlockPubSub, func(_ context.Context, m proto.Message) error {
			b, err := blocks.NewSignedBeaconBlock(m)
			if err != nil {
				return fmt.Errorf("create signed beacon block: %w", err)
			}
			s.setSeenBlockIndexSlot(b.Block().Slot(), b.Block().ProposerIndex())
			return nil
		}, nil
	case p2p.GossipAggregateAndProofMessage:
		return s.validateAggregateAndProof, s.beaconAggregateProofSubscriber, nil
	case p2p.GossipExitMessage:
		return s.validateVoluntaryExit, s.voluntaryExitSubscriber, nil
	case p2p.GossipProposerSlashingMessage:
		return s.validateProposerSlashing, s.proposerSlashingSubscriber, nil
	case p2p.GossipAttesterSlashingMessage:
		return s.validateAttesterSlashing, s.attesterSlashingSubscriber, nil
	case p2p.GossipAttestationMessage:
		return s.validateCommitteeIndexBeaconAttestation, s.committeeIndexBeaconAttestationSubscriber, nil
	case p2p.GossipContributionAndProofMessage:
		return s.validateSyncContributionAndProof, s.syncContributionAndProofSubscriber, nil
	case p2p.GossipSyncCommitteeMessage:
		return s.validateSyncCommitteeMessage, s.syncCommitteeMessageSubscriber, nil
	case p2p.GossipBlsToExecutionChangeMessage:
		return s.validateBlsToExecutionChange, s.blsToExecutionChangeSubscriber, nil
	case p2p.GossipBlobSidecarMessage:
		return s.validateBlob, s.blobSubscriber, nil
	case p2p.GossipDataColumnSidecarMessage:
		// The subscriber also reconstructs columns from the execution client.
		return s.validateDataColumn, func(ctx context.Context, m proto.Message) error {
			var (
				ro  blocks.RODataColumn
				err error
			)

			switch dc := m.(type) {
			case *ethpb.DataColumnSidecar:
				ro, err = blocks.NewRODataColumn(dc)
			case *ethpb.DataColumnSidecarGloas:
				ro, err = blocks.NewRODataColumnGloas(dc)
			default:
				return errWrongMessage
			}
			if err != nil {
				return fmt.Errorf("create RODataColumn: %w", err)
			}

			err = s.receiveDataColumnSidecar(ctx, blocks.NewVerifiedRODataColumn(ro))
			if err != nil {
				return fmt.Errorf("receive data column sidecar: %w", err)
			}
			return nil
		}, nil
	case p2p.GossipPayloadAttestationMessageMessage:
		return s.validatePayloadAttestation, s.payloadAttestationSubscriber, nil
	case p2p.GossipExecutionPayloadEnvelopeMessage:
		return s.validateExecutionPayloadEnvelope, s.executionPayloadEnvelopeSubscriber, nil
	case p2p.GossipExecutionPayloadBidMessage:
		return s.validateExecutionPayloadBidGossip, s.executionPayloadBidSubscriber, nil
	case p2p.GossipSignedProposerPreferencesMessage:
		return s.validateSignedProposerPreferencesGossip, s.signedProposerPreferencesSubscriber, nil
	}
	return nil, nil, fmt.Errorf("no gossip validator for topic %s", name)
}
