package sync

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution/blockhash"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	prysmTime "github.com/OffchainLabs/prysm/v7/time"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

func (s *Service) validateExecutionPayloadEnvelope(ctx context.Context, pid peer.ID, msg *pubsub.Message) (pubsub.ValidationResult, error) {
	if pid == s.cfg.p2p.PeerID() {
		return pubsub.ValidationAccept, nil
	}
	if s.cfg.initialSync.Syncing() {
		return pubsub.ValidationIgnore, nil
	}
	receivedTime := prysmTime.Now()

	ctx, span := trace.StartSpan(ctx, "sync.validateExecutionPayloadEnvelope")
	defer span.End()

	if msg.Topic == nil {
		return pubsub.ValidationReject, p2p.ErrInvalidTopic
	}

	s.validateEnvelopeLock.Lock()
	defer s.validateEnvelopeLock.Unlock()

	m, err := s.decodePubsubMessage(msg)
	if err != nil {
		tracing.AnnotateError(span, err)
		return pubsub.ValidationReject, err
	}

	signedEnvelope, ok := m.(*ethpb.SignedExecutionPayloadEnvelope)
	if !ok {
		return pubsub.ValidationReject, errWrongMessage
	}
	e, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signedEnvelope)
	if err != nil {
		log.WithError(err).Error("failed to create read only signed payload execution envelope")
		return pubsub.ValidationIgnore, err
	}
	v := s.newExecutionPayloadEnvelopeVerifier(e, verification.GossipExecutionPayloadEnvelopeRequirements)

	env, err := e.Envelope()
	if err != nil {
		return pubsub.ValidationIgnore, err
	}

	// [IGNORE] The envelope's block root envelope.block_root has been seen (via gossip or non-gossip sources)
	// (a client MAY queue payload for processing once the block is retrieved).
	if err := v.VerifyBlockRootSeen(func(root [32]byte) bool { return s.cfg.chain.HasBlock(ctx, root) }); err != nil {
		return s.queuePendingPayloadEnvelope(ctx, pid, v, env, signedEnvelope)
	}
	root := env.BeaconBlockRoot()
	// [IGNORE] The node has not seen another valid SignedExecutionPayloadEnvelope for this block root from this builder.
	if s.hasSeenPayloadEnvelope(root, env.BuilderIndex()) || s.cfg.chain.HasFullNode(root) {
		return pubsub.ValidationIgnore, nil
	}
	finalized := s.cfg.chain.FinalizedCheckpt()
	if finalized == nil {
		return pubsub.ValidationIgnore, errors.New("nil finalized checkpoint")
	}
	// [IGNORE] The envelope is from a slot greater than or equal to the latest finalized slot --
	// i.e. validate that envelope.slot >= compute_start_slot_at_epoch(store.finalized_checkpoint.epoch).
	if err := v.VerifySlotAboveFinalized(finalized.Epoch); err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [REJECT] block passes validation.
	if err := v.VerifyBlockRootValid(s.hasBadBlock); err != nil {
		return pubsub.ValidationReject, err
	}

	// Let block be the block with envelope.beacon_block_root.
	block, err := s.cfg.beaconDB.Block(ctx, root)
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	// A seen block may live in the init-sync cache but not yet in the DB, so Block can return (nil, nil).
	if err := blocks.BeaconBlockIsNil(block); err != nil {
		return pubsub.ValidationIgnore, nil
	}
	// [REJECT] block.slot equals envelope.slot.
	if err := v.VerifySlotMatchesBlock(block.Block().Slot()); err != nil {
		return pubsub.ValidationReject, err
	}

	// Let bid alias block.body.signed_execution_payload_bid.message
	// (notice that this can be obtained from the state.latest_execution_payload_bid).
	bid, err := block.Block().Body().ExecutionPayloadBid()
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [REJECT] envelope.parent_beacon_block_root == block.parent_root, payload.prev_randao == bid.prev_randao,
	// payload.gas_limit == bid.gas_limit, payload.parent_hash == state.latest_block_hash and
	// payload.timestamp == compute_time_at_slot(state.genesis_time, block.slot).
	if err := v.VerifyPayloadMatchesBlock(block.Block(), bid, s.cfg.clock.GenesisTime()); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] envelope.builder_index == bid.builder_index.
	if err := v.VerifyBuilderValid(bid); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] payload.block_hash == bid.block_hash.
	if err := v.VerifyPayloadHash(bid); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] hash_tree_root(envelope.execution_requests) == bid.execution_requests_root.
	if err := v.VerifyExecutionRequestsRoot(bid); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] The execution request counts are within their limits.
	if err := v.VerifyExecutionRequestsLimits(); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] The number of withdrawals is within the limit.
	if err := v.VerifyWithdrawalsLimit(); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] The number of transactions is within the limit implied by the parent payload's gas limit.
	parentGasLimit, err := s.cfg.chain.GasLimit(block.Block().ParentRoot(), bid.ParentBlockHash())
	if err := v.VerifyTransactionsLimit(bid, parentGasLimit, err == nil); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] The payload contains no empty transactions.
	if err := v.VerifyNoEmptyTransactions(); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] hash_tree_root(payload.withdrawals) == hash_tree_root(state.payload_expected_withdrawals).
	// The post-state comes only from the hot or epoch boundary state cache, so this never replays a state,
	// and the verifier only reads it.
	st := s.cfg.stateGen.StateByRootIfCachedNoCopy(root)
	if st == nil {
		return pubsub.ValidationIgnore, errors.New("block post-state not cached")
	}
	if err := v.VerifyWithdrawalsMatchExpected(st); err != nil {
		return pubsub.ValidationReject, err
	}

	var pubkey [fieldparams.BLSPubkeyLength]byte
	if env.BuilderIndex() == params.BeaconConfig().BuilderIndexSelfBuild {
		pubkey, err = s.cfg.chain.HeadValidatorIndexToPublicKey(ctx, block.Block().ProposerIndex())
		if err != nil {
			return pubsub.ValidationIgnore, err
		}
	} else {
		pk, err := s.cfg.chain.BuilderPubkey(root)
		if err != nil {
			return pubsub.ValidationIgnore, err
		}
		if pk == nil {
			return pubsub.ValidationIgnore, errors.New("unknown builder pubkey")
		}
		pubkey = *pk
	}
	if pubkey == [fieldparams.BLSPubkeyLength]byte{} {
		return pubsub.ValidationIgnore, errors.New("unknown pubkey")
	}

	// [REJECT] signed_execution_payload_envelope.signature is valid with respect to the builder's public key.
	if err := v.VerifySignatureWithPubkey(pubkey, s.cfg.clock.GenesisValidatorsRoot()); err != nil {
		return pubsub.ValidationReject, err
	}
	if features.Get().DisableGossipBlockHashCheck {
		v.SatisfyRequirement(verification.RequireExecutionBlockHashValid)
	} else if err := v.VerifyExecutionBlockHash(); err != nil {
		return blockHashResult(err), err
	}
	s.setSeenPayloadEnvelope(root, env.BuilderIndex())
	msg.ValidatorData = signedEnvelope
	startTime, err := slots.StartTime(s.cfg.clock.GenesisTime(), env.Slot())
	if err == nil {
		syncExecutionPayloadEnvelopeArrivalDelaySeconds.Observe(receivedTime.Sub(startTime).Seconds())
	} else {
		log.WithError(err).WithField("slot", env.Slot()).Debug("Could not compute execution payload envelope slot start time")
	}

	// execution_payload_gossip fires once the envelope passes gossip validation.
	if s.cfg.operationNotifier != nil {
		s.cfg.operationNotifier.OperationFeed().Send(&feed.Event{
			Type: operation.ExecutionPayloadGossipReceived,
			Data: &operation.ExecutionPayloadGossipReceivedData{
				Slot:         env.Slot(),
				BuilderIndex: env.BuilderIndex(),
				BlockHash:    env.BlockHash(),
				BlockRoot:    env.BeaconBlockRoot(),
			},
		})
	}

	return pubsub.ValidationAccept, nil
}

// queuePendingPayloadEnvelope verifies the builder signature and queues the
// envelope for processing once the corresponding block arrives.
func (s *Service) queuePendingPayloadEnvelope(
	ctx context.Context,
	pid peer.ID,
	v verification.ExecutionPayloadEnvelopeVerifier,
	env interfaces.ROExecutionPayloadEnvelope,
	signedEnvelope *ethpb.SignedExecutionPayloadEnvelope,
) (pubsub.ValidationResult, error) {
	currentSlot := s.cfg.clock.CurrentSlot()
	if env.Slot() != currentSlot {
		log.WithField("envelopeSlot", env.Slot()).WithField("currentSlot", currentSlot).Debug("Ignoring payload envelope not for current slot")
		return pubsub.ValidationIgnore, nil
	}
	st, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	currentEpoch := slots.ToEpoch(currentSlot)
	stateEpoch := slots.ToEpoch(st.Slot())
	proposerInLookahead := (stateEpoch == currentEpoch || stateEpoch+1 == currentEpoch)
	builderIdx := uint64(env.BuilderIndex())
	isSelfBuild := builderIdx == uint64(params.BeaconConfig().BuilderIndexSelfBuild)
	root := env.BeaconBlockRoot()
	if signedEnvelope == nil || signedEnvelope.Message == nil || signedEnvelope.Message.Payload == nil {
		return pubsub.ValidationIgnore, errNilMessage
	}
	s.pendingEnvelopeLock.Lock()
	defer s.pendingEnvelopeLock.Unlock()
	inner, rootExists := s.pendingPayloadEnvelopes[root]
	if !isSelfBuild && len(s.pendingPayloadEnvelopes) >= maxPendingPayloadRoots {
		log.Debug("Too many pending payload roots, ignoring new payload envelope")
		return pubsub.ValidationIgnore, nil
	}
	if !isSelfBuild && len(inner) >= maxPendingBuildersPerRoot {
		log.Debug("Too many pending builders for root, ignoring new payload envelope")
		return pubsub.ValidationIgnore, nil
	}

	// Per-slot self-build state resets each slot.
	if isSelfBuild && s.selfBuildSlot != currentSlot {
		s.selfBuildSlot = currentSlot
		s.selfBuildSigFailures = 0
		s.selfBuildSeenProposers = make(map[primitives.ValidatorIndex]struct{})
	}
	if isSelfBuild && s.selfBuildSigFailures >= maxSelfBuildSigFailures {
		log.Debug("Ignoring self-built payload envelope because of too many signature failures")
		return pubsub.ValidationIgnore, nil
	}

	if !isSelfBuild || proposerInLookahead {
		if isSelfBuild {
			// Cap self-build at one queued payload per valid proposer per slot.
			proposerIdx, err := helpers.BeaconProposerIndexAtSlot(ctx, st, currentSlot)
			if err != nil {
				return pubsub.ValidationIgnore, err
			}
			if _, seen := s.selfBuildSeenProposers[proposerIdx]; seen {
				log.Debug("Already queued a self-built payload for this proposer this slot, ignoring")
				return pubsub.ValidationIgnore, nil
			}
			if err := v.VerifySignature(ctx, st); err != nil {
				s.selfBuildSigFailures++
				log.WithError(err).Debug("Ignoring self-built payload with invalid signature")
				return pubsub.ValidationIgnore, nil
			}
			// Record only after a valid signature so a bad envelope cannot reserve the proposer's slot.
			s.selfBuildSeenProposers[proposerIdx] = struct{}{}
		} else if err := v.VerifySignature(ctx, st); err != nil {
			// The envelope's block is unknown, so the head state used here may be on a different branch, do not penalize the peer.
			return pubsub.ValidationIgnore, err
		}
	} else {
		log.Debug("Ignoring payload envelope from self-build outside of the Lookahead window")
		return pubsub.ValidationIgnore, nil
	}
	if !features.Get().DisableGossipBlockHashCheck {
		if err := v.VerifyExecutionBlockHash(); err != nil {
			return blockHashResult(err), err
		}
	}
	if !rootExists {
		inner = make(map[uint64]*ethpb.SignedExecutionPayloadEnvelope)
		s.pendingPayloadEnvelopes[root] = inner
	} else {
		for existingBuilderIdx, existing := range inner {
			if existing == nil || existing.Message == nil || existing.Message.Payload == nil {
				delete(inner, existingBuilderIdx)
				log.Debug("Removed malformed pending payload envelope")
				continue
			}
			if existing.Message.Payload.SlotNumber != signedEnvelope.Message.Payload.SlotNumber {
				log.Debug("Ignoring payload envelope with mismatched slot")
				return pubsub.ValidationIgnore, nil
			}
			break
		}
	}
	if _, exists := inner[builderIdx]; exists {
		log.Debug("Already have a pending payload envelope for this builder and root, ignoring")
		return pubsub.ValidationIgnore, nil
	}
	inner[builderIdx] = signedEnvelope

	s.pendingQueueLock.RLock()
	inPendingQueue := s.hasPendingBlock(root)
	s.pendingQueueLock.RUnlock()
	if !rootExists && !inPendingQueue && !s.cfg.chain.InForkchoice(root) && !s.cfg.chain.BlockBeingSynced(root) {
		go s.requestBlocksAccountable(s.ctx, pid, [][32]byte{root}, nil)
	}
	return pubsub.ValidationIgnore, nil
}

func (s *Service) executionPayloadEnvelopeSubscriber(ctx context.Context, msg proto.Message) error {
	e, ok := msg.(*ethpb.SignedExecutionPayloadEnvelope)
	if !ok {
		return errWrongMessage
	}
	env, err := blocks.WrappedROSignedExecutionPayloadEnvelope(e)
	if err != nil {
		return errors.Wrap(err, "could not wrap signed execution payload envelope")
	}
	if err := s.cfg.chain.ReceiveExecutionPayloadEnvelope(ctx, env); err != nil {
		if blockchain.IsInvalidBlock(err) {
			envelope, envErr := env.Envelope()
			if envErr == nil {
				s.setBadPayload(ctx, envelope.BeaconBlockRoot())
			} else {
				log.WithError(envErr).Error("failed to get envelope from signed execution payload envelope")
			}
		}
		return err
	}
	if s.chainIsStarted() {
		go func() {
			if err := s.processPendingBlocks(s.ctx); err != nil {
				log.WithError(err).Debug("Could not process pending blocks after envelope receipt")
			}
		}()
	}
	return nil
}

func (s *Service) hasSeenPayloadEnvelope(root [32]byte, builderIdx primitives.BuilderIndex) bool {
	if s.seenPayloadEnvelopeCache == nil {
		return false
	}

	b := append(bytesutil.Bytes32(uint64(builderIdx)), root[:]...)
	_, seen := s.seenPayloadEnvelopeCache.Get(string(b))
	return seen
}

func (s *Service) setSeenPayloadEnvelope(root [32]byte, builderIdx primitives.BuilderIndex) {
	if s.seenPayloadEnvelopeCache == nil {
		return
	}

	b := append(bytesutil.Bytes32(uint64(builderIdx)), root[:]...)
	s.seenPayloadEnvelopeCache.Add(string(b), true)
}

func blockHashResult(err error) pubsub.ValidationResult {
	if errors.Is(err, blockhash.ErrMismatch) {
		return pubsub.ValidationReject
	}
	return pubsub.ValidationIgnore
}
