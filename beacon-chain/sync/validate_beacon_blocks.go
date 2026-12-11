package sync

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	blockfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/block"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution/blockhash"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/rand"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	prysmTime "github.com/OffchainLabs/prysm/v7/time"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

var (
	ErrOptimisticParent         = errors.New("parent of the block is optimistic")
	errRejectCommitmentLen      = errors.New("[REJECT] The length of KZG commitments is less than or equal to the limitation defined in Consensus Layer")
	ErrSlashingSignatureFailure = errors.New("proposer slashing signature verification failed")
	errBlockSlotNotAfterParent  = errors.New("block slot is not higher than its parent slot")
)

// validateBeaconBlockPubSub checks that the incoming block has a valid BLS signature.
// Blocks that have already been seen are ignored. If the BLS signature is any valid signature,
// this method rebroadcasts the message.
func (s *Service) validateBeaconBlockPubSub(ctx context.Context, pid peer.ID, msg *pubsub.Message) (pubsub.ValidationResult, error) {
	receivedTime := prysmTime.Now()
	// Validation runs on publish (not just subscriptions), so we should approve any message from
	// ourselves.
	if pid == s.cfg.p2p.PeerID() {
		return pubsub.ValidationAccept, nil
	}

	// We should not attempt to process blocks until fully synced, but propagation is OK.
	if s.cfg.initialSync.Syncing() {
		return pubsub.ValidationIgnore, nil
	}

	ctx, span := trace.StartSpan(ctx, "sync.validateBeaconBlockPubSub")
	defer span.End()

	s.validateBlockLock.Lock()
	defer s.validateBlockLock.Unlock()

	m, err := s.decodePubsubMessage(msg)
	if err != nil {
		tracing.AnnotateError(span, err)
		return pubsub.ValidationReject, errors.Wrap(err, "Could not decode message")
	}

	blk, ok := m.(interfaces.ReadOnlySignedBeaconBlock)
	if !ok {
		return pubsub.ValidationReject, errors.New("msg is not ethpb.ReadOnlySignedBeaconBlock")
	}

	if blk.IsNil() || blk.Block().IsNil() {
		return pubsub.ValidationReject, errors.New("block.Block is nil")
	}

	if blk.Version() >= version.Gloas && len(blk.Block().Body().Deposits()) != 0 {
		return pubsub.ValidationReject, errors.New("block must not contain deposits")
	}

	// Broadcast the block on a feed to notify other services in the beacon node
	// of a received block (even if it does not process correctly through a state transition).
	s.cfg.blockNotifier.BlockFeed().Send(&feed.Event{
		Type: blockfeed.ReceivedBlock,
		Data: &blockfeed.ReceivedBlockData{
			SignedBlock: blk,
		},
	})

	if s.slasherEnabled {
		// Feed the block header to slasher if enabled. This action
		// is done in the background to avoid adding more load to this critical code path.
		go func() {
			blockHeader, err := interfaces.SignedBeaconBlockHeaderFromBlockInterface(blk)
			if err != nil {
				log.WithError(err).WithField("blockSlot", blk.Block().Slot()).Warn("Could not extract block header")
				return
			}
			s.cfg.slasherBlockHeadersFeed.Send(blockHeader)
		}()
	}

	// Verify the block is the first block received for the proposer for the slot.
	if s.hasSeenBlockIndexSlot(blk.Block().Slot(), blk.Block().ProposerIndex()) {
		// Attempt to detect and broadcast equivocation before ignoring
		err = s.detectAndBroadcastEquivocation(ctx, blk, receivedTime)
		if err != nil {
			// If signature verification fails, reject the block
			if errors.Is(err, ErrSlashingSignatureFailure) {
				return pubsub.ValidationReject, err
			}
			// In case there is some other error log but don't reject
			log.WithError(err).Debug("Could not detect/broadcast equivocation")
		}
		return pubsub.ValidationIgnore, nil
	}

	genesisTime := s.cfg.clock.GenesisTime()
	if err := slots.VerifyTime(genesisTime, blk.Block().Slot(), earlyBlockProcessingTolerance); err != nil {
		log.WithError(err).WithFields(getBlockFields(blk)).Debug("Ignored block: could not verify slot time")
		return pubsub.ValidationIgnore, nil
	}

	// These checks are cheap and do not need the block root, so run them before hashing the block.
	cp := s.cfg.chain.FinalizedCheckpt()
	startSlot, err := slots.EpochStart(cp.Epoch)
	if err != nil {
		log.WithError(err).WithFields(getBlockFields(blk)).Debug("Ignored block: could not calculate epoch start slot")
		return pubsub.ValidationIgnore, nil
	}
	if startSlot >= blk.Block().Slot() {
		err := fmt.Errorf("finalized slot %d greater or equal to block slot %d", startSlot, blk.Block().Slot())
		log.WithFields(getBlockFields(blk)).Debug(err)
		return pubsub.ValidationIgnore, err
	}

	parentRoot := blk.Block().ParentRoot()
	if s.cfg.chain.ShouldIgnoreData(parentRoot, blk.Block().Slot()) {
		log.WithFields(getBlockFields(blk)).Debug("Ignoring block with canonical parent before justified checkpoint")
		ignoredPreJustifiedBlockCount.Inc()
		return pubsub.ValidationIgnore, nil
	}

	blockRoot, err := blk.Block().HashTreeRoot()
	if err != nil {
		log.WithError(err).WithFields(getBlockFields(blk)).Debug("Ignored block")
		return pubsub.ValidationIgnore, nil
	}
	if s.cfg.beaconDB.HasBlock(ctx, blockRoot) {
		return pubsub.ValidationIgnore, nil
	}
	// Check if parent is a bad block and then reject the block.
	if s.hasBadBlock(blk.Block().ParentRoot()) {
		// The execution engine already completed the verification of the parent's payload and found it INVALID:
		// the Bellatrix gossip rules ignore such a block instead of rejecting it.
		if blk.Version() < version.Gloas && s.hasInvalidPayloadBlock(blk.Block().ParentRoot()) {
			s.setInvalidPayloadBlock(ctx, blockRoot)
			err := fmt.Errorf("received block with root %#x that has a parent %#x with an invalid execution payload", blockRoot, blk.Block().ParentRoot())
			log.WithError(err).WithFields(getBlockFields(blk)).Debug("Ignored block with an invalid execution payload parent")
			return pubsub.ValidationIgnore, err
		}
		s.setBadBlock(ctx, blockRoot)
		err := fmt.Errorf("received block with root %#x that has an invalid parent %#x", blockRoot, blk.Block().ParentRoot())
		log.WithError(err).WithFields(getBlockFields(blk)).Debug("Received block with an invalid parent")
		return pubsub.ValidationReject, err
	}
	if res, err := s.validateExecutionPayloadBidParentValid(ctx, blk.Block()); err != nil {
		return res, err
	}

	s.pendingQueueLock.RLock()
	if s.hasPendingBlock(blockRoot) {
		s.pendingQueueLock.RUnlock()
		return pubsub.ValidationIgnore, nil
	}
	s.pendingQueueLock.RUnlock()

	// Add metrics for block arrival time subtracts slot start time.
	if err := captureArrivalTimeMetric(genesisTime, blk.Block().Slot()); err != nil {
		log.WithError(err).WithFields(getBlockFields(blk)).Debug("Ignored block: could not capture arrival time metric")
		return pubsub.ValidationIgnore, nil
	}

	// Handle block when the parent is unknown.
	if !s.cfg.chain.HasBlock(ctx, parentRoot) {
		if res, err := s.verifyPendingBlockSignature(ctx, pid, blk, blockRoot); err != nil {
			log.WithError(err).WithFields(getBlockFields(blk)).Debug("Could not verify block signature")
			return res, err
		}
		s.pendingQueueLock.Lock()
		alreadyQueued := s.hasPendingBlock(blockRoot)
		if err := s.insertBlockToPendingQueue(blk.Block().Slot(), blk, blockRoot); err != nil {
			s.pendingQueueLock.Unlock()
			log.WithError(err).WithFields(getBlockFields(blk)).Debug("Could not insert block to pending queue")
			return pubsub.ValidationIgnore, err
		}
		newlyQueued := !alreadyQueued && s.hasPendingBlock(blockRoot)
		gap := firstMissingAncestor(s.seenPendingBlocks, parentLink{root: parentRoot, childSlot: blk.Block().Slot()})
		s.pendingQueueLock.Unlock()

		// Request the parent only for a newly queued block.
		// Ask the best peers only if the head state expects this proposer.
		// The pending queue then requests it again on every tick, in case this fails.
		// Else, ask only the sender, which must have all the ancestors since it validated the block.
		// If the parent is pending, ask for its first missing ancestor, so each new block of the branch retries it.
		if newlyQueued {
			if s.isExpectedProposer(ctx, blk) {
				go func() {
					if err := s.sendBatchRootRequest(s.ctx, [][32]byte{parentRoot}, map[[32]byte]primitives.Slot{parentRoot: blk.Block().Slot()}, rand.NewGenerator()); err != nil {
						log.WithError(err).WithFields(getBlockFields(blk)).Debug("Could not request unknown parent block")
					}
				}()
			} else {
				go func() {
					// We may already have the parent of the oldest pending ancestor. The pending queue then processes it.
					if s.cfg.chain.HasBlock(s.ctx, gap.root) {
						return
					}

					s.requestBlocksAccountable(s.ctx, pid, [][32]byte{gap.root}, map[[32]byte]primitives.Slot{gap.root: gap.childSlot})
				}()
			}
		}
		err := errors.Errorf("unknown parent for block with slot %d and parent root %#x", blk.Block().Slot(), parentRoot)
		log.WithError(err).WithFields(getBlockFields(blk)).Debug("Could not identify parent for block")
		return pubsub.ValidationIgnore, err
	}
	if res, err := s.validateExecutionPayloadBidParentSeen(ctx, blk.Block()); res == pubsub.ValidationIgnore {
		if sigRes, sigErr := s.verifyPendingBlockSignature(ctx, pid, blk, blockRoot); sigErr != nil {
			log.WithError(sigErr).WithFields(getBlockFields(blk)).Debug("Could not verify block signature")
			return sigRes, sigErr
		}
		s.pendingQueueLock.Lock()
		if qErr := s.insertBlockToPendingQueue(blk.Block().Slot(), blk, blockRoot); qErr != nil {
			s.pendingQueueLock.Unlock()
			log.WithError(qErr).WithFields(getBlockFields(blk)).Debug("Could not insert block to pending queue")
			return pubsub.ValidationIgnore, qErr
		}
		s.pendingQueueLock.Unlock()
		go s.requestPayloadEnvelope(blk.Block().ParentRoot())
		log.WithError(err).WithFields(getBlockFields(blk)).Debug("Parent payload not yet available, queuing block")
		return pubsub.ValidationIgnore, err
	}

	if res, err := s.validateExecutionPayloadBid(ctx, blk.Block()); err != nil {
		if res == pubsub.ValidationReject {
			s.setBadBlock(ctx, blockRoot)
		}
		return res, err
	}

	err = s.validateBeaconBlock(ctx, blk, blockRoot)
	if err != nil {
		if errors.Is(err, blocks.ErrInvalidSignature) {
			s.downscorePeer(pid, "invalidBlockSignature")
			return pubsub.ValidationReject, err
		}
		if s.hasBadBlock(blockRoot) || errors.Is(err, blocks.ErrInvalidProposerIndex) || errors.Is(err, errBlockSlotNotAfterParent) || errors.Is(err, blockhash.ErrMismatch) {
			log.WithError(err).WithFields(getBlockFields(blk)).Debug("Could not validate beacon block")
			return pubsub.ValidationReject, err
		}
		if !errors.Is(err, ErrOptimisticParent) {
			log.WithError(err).WithFields(getBlockFields(blk)).Debug("Could not validate beacon block")
			return pubsub.ValidationIgnore, err
		}
	}

	// Record attribute of valid block.
	span.SetAttributes(trace.Int64Attribute("slotInEpoch", int64(blk.Block().Slot()%params.BeaconConfig().SlotsPerEpoch)))
	blkPb, err := blk.Proto()
	if err != nil {
		log.WithError(err).WithFields(getBlockFields(blk)).Debug("Could not convert beacon block to protobuf type")
		return pubsub.ValidationIgnore, err
	}
	msg.ValidatorData = blkPb // Used in downstream subscriber

	// Log the arrival time of the accepted block
	graffiti := blk.Block().Body().Graffiti()
	startTime, err := slots.StartTime(genesisTime, blk.Block().Slot())
	logFields := logrus.Fields{
		"blockSlot":     blk.Block().Slot(),
		"proposerIndex": blk.Block().ProposerIndex(),
		"graffiti":      string(graffiti[:]),
	}
	if err != nil {
		log.WithError(err).WithFields(logFields).Warn("Received block, could not report timing information.")
		return pubsub.ValidationAccept, nil
	}
	sinceSlotStartTime := receivedTime.Sub(startTime)
	validationTime := prysmTime.Now().Sub(receivedTime)
	logFields["sinceSlotStartTime"] = sinceSlotStartTime
	logFields["validationTime"] = validationTime
	log.WithFields(logFields).Debug("Received block")

	blockArrivalGossipSummary.Observe(float64(sinceSlotStartTime.Milliseconds()))
	blockVerificationGossipSummary.Observe(float64(validationTime.Milliseconds()))

	if s.cfg.operationNotifier != nil {
		s.cfg.operationNotifier.OperationFeed().Send(&feed.Event{
			Type: operation.BlockGossipReceived,
			Data: &operation.BlockGossipReceivedData{
				SignedBlock: blk,
			},
		})
	}

	return pubsub.ValidationAccept, nil
}

func (s *Service) validateBeaconBlock(ctx context.Context, blk interfaces.ReadOnlySignedBeaconBlock, blockRoot [32]byte) error {
	ctx, span := trace.StartSpan(ctx, "sync.validateBeaconBlock")
	defer span.End()

	if err := validateDenebBeaconBlock(blk.Block()); err != nil {
		s.setBadBlock(ctx, blockRoot)
		return err
	}

	verifyingState, err := s.validatePhase0Block(ctx, blk, blockRoot)
	if err != nil {
		return err
	}
	if verifyingState == nil {
		return errors.New("could not get verifying state")
	}

	err = s.validateBellatrixBeaconBlock(ctx, verifyingState, blk.Block())
	if err != nil && !errors.Is(err, ErrOptimisticParent) {
		// for other kinds of errors, set this block as a bad block.
		s.setBadBlock(ctx, blockRoot)
		return err
	}
	if hashErr := validateExecutionBlockHash(blk.Block()); hashErr != nil {
		return hashErr
	}
	return err
}

func validateExecutionBlockHash(blk interfaces.ReadOnlyBeaconBlock) error {
	if features.Get().DisableGossipBlockHashCheck || blk.Version() < version.Bellatrix || blk.Version() >= version.Gloas {
		return nil
	}
	body := blk.Body()
	isExecution, err := blocks.IsExecutionBlock(body)
	if err != nil || !isExecution {
		return err
	}
	payload, err := body.Execution()
	if err != nil {
		return err
	}
	if payload.IsBlinded() {
		return nil
	}
	var parentRoot *[32]byte
	if blk.Version() >= version.Deneb {
		root := blk.ParentRoot()
		parentRoot = &root
	}
	var requests enginev1.ExecutionRequester
	if blk.Version() >= version.Electra {
		r, err := body.ExecutionRequests()
		if err != nil {
			return err
		}
		requests = r
	}
	return blockhash.Verify(payload, parentRoot, requests)
}

// Validates beacon block according to phase 0 validity conditions.
// - Checks that the parent is in our forkchoice tree.
// - Validates that the proposer signature is valid.
// - Validates that the proposer index is valid.
// Returns a state that has compatible Randao Mix and active validator indices as the block's parent state advanced to the block's slot.
// This state can be used for further block validations.
func (s *Service) validatePhase0Block(ctx context.Context, blk interfaces.ReadOnlySignedBeaconBlock, blockRoot [32]byte) (state.ReadOnlyBeaconState, error) {
	if !s.cfg.chain.InForkchoice(blk.Block().ParentRoot()) {
		s.setBadBlock(ctx, blockRoot)
		return nil, blockchain.ErrNotDescendantOfFinalized
	}

	// [REJECT] The block is from a higher slot than its parent.
	parentSlot, err := s.cfg.chain.RecentBlockSlot(blk.Block().ParentRoot())
	if err != nil {
		return nil, err
	}
	if parentSlot >= blk.Block().Slot() {
		return nil, errors.Wrapf(errBlockSlotNotAfterParent, "block slot %d, parent slot %d", blk.Block().Slot(), parentSlot)
	}

	verifyingState, err := s.blockVerifyingState(ctx, blk)
	if err != nil {
		return nil, err
	}
	if err := blocks.VerifyBlockSignatureUsingCurrentFork(verifyingState, blk, blockRoot); err != nil {
		return nil, err
	}
	idx, err := helpers.BeaconProposerIndexAtSlot(ctx, verifyingState, blk.Block().Slot())
	if err != nil {
		return nil, err
	}
	if blk.Block().ProposerIndex() != idx {
		s.setBadBlock(ctx, blockRoot)
		return nil, errors.New("incorrect proposer index")
	}
	return verifyingState, nil
}

// blockVerifyingState returns the appropriate state to verify the signature and proposer index of the given block.
// The returned state is guaranteed to be at the same epoch as the block's epoch, and have the same randao mix and active validator indices as the
// block's parent state advanced to the block's slot.
func (s *Service) blockVerifyingState(ctx context.Context, blk interfaces.ReadOnlySignedBeaconBlock) (state.ReadOnlyBeaconState, error) {
	headRoot, err := s.cfg.chain.HeadRoot(ctx)
	if err != nil {
		return nil, err
	}
	parentRoot := blk.Block().ParentRoot()
	blockSlot := blk.Block().Slot()
	blockEpoch := slots.ToEpoch(blockSlot)
	headSlot := s.cfg.chain.HeadSlot()
	headEpoch := slots.ToEpoch(headSlot)
	// Use head if it's the parent
	if bytes.Equal(parentRoot[:], headRoot) {
		// If they are in the same epoch, then we can return the head state directly
		if blockEpoch == headEpoch {
			return s.cfg.chain.HeadStateReadOnly(ctx)
		}
		// Otherwise, we need to process the head state to the block's slot
		headState, err := s.cfg.chain.HeadState(ctx)
		if err != nil {
			return nil, err
		}
		return transition.ProcessSlotsUsingNextSlotCache(ctx, headState, parentRoot[:], blk.Block().Slot())
	}
	// If head and block are in the same epoch and head is compatible with the parent's dependent root, then use head
	if blockEpoch == headEpoch {
		headDependent, err := s.cfg.chain.DependentRootForEpoch([32]byte(headRoot), blockEpoch)
		if err != nil {
			return nil, err
		}
		parentDependent, err := s.cfg.chain.DependentRootForEpoch([32]byte(parentRoot), blockEpoch)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(headDependent[:], parentDependent[:]) {
			return s.cfg.chain.HeadStateReadOnly(ctx)
		}
	}
	// Otherwise retrieve the the parent state and advance it to the block's slot
	roblock, err := consensusblocks.NewROBlockWithRoot(blk, [32]byte{}) // root is not used.
	if err != nil {
		return nil, err
	}
	parentState, err := s.cfg.chain.GetBlockPreState(ctx, roblock)
	if err != nil {
		return nil, err
	}
	parentEpoch := slots.ToEpoch(parentState.Slot())
	if blockEpoch == parentEpoch {
		return parentState, nil
	}
	return transition.ProcessSlotsUsingNextSlotCache(ctx, parentState, parentRoot[:], blk.Block().Slot())
}

func validateDenebBeaconBlock(blk interfaces.ReadOnlyBeaconBlock) error {
	if blk.Version() < version.Deneb || blk.Version() >= version.Gloas {
		return nil
	}
	commits, err := blk.Body().BlobKzgCommitments()
	if err != nil {
		return errors.New("unable to read commitments from deneb block")
	}
	// [REJECT] The length of KZG commitments is less than or equal to the limitation defined in Consensus Layer
	// -- i.e. validate that len(body.signed_beacon_block.message.blob_kzg_commitments) <= MAX_BLOBS_PER_BLOCK

	maxBlobsPerBlock := params.BeaconConfig().MaxBlobsPerBlock(blk.Slot())
	if len(commits) > maxBlobsPerBlock {
		return errors.Wrapf(errRejectCommitmentLen, "%d > %d", len(commits), maxBlobsPerBlock)
	}
	return nil
}

// validateBellatrixBeaconBlock validates the block for the Bellatrix fork.
// The verifying state is used only to check if the chain is execution enabled.
//
// spec code:
//
//	If the execution is enabled for the block -- i.e. is_execution_enabled(state, block.body) then validate the following:
//	   [REJECT] The block's execution payload timestamp is correct with respect to the slot --
//	   i.e. execution_payload.timestamp == compute_timestamp_at_slot(state, block.slot).
//
//	   If execution_payload verification of block's parent by an execution node is not complete:
//	      [REJECT] The block's parent (defined by block.parent_root) passes all validation (excluding execution
//	       node verification of the block.body.execution_payload).
//	   otherwise:
//	      [IGNORE] The block's parent (defined by block.parent_root) passes all validation (including execution
//	       node verification of the block.body.execution_payload).
func (s *Service) validateBellatrixBeaconBlock(ctx context.Context, verifyingState state.ReadOnlyBeaconState, blk interfaces.ReadOnlyBeaconBlock) error {
	if blk.Version() >= version.Gloas {
		return nil
	}

	// Error if block and state are not the same version
	if verifyingState.Version() != blk.Version() {
		return errors.New("block and state are not the same version")
	}

	body := blk.Body()
	executionEnabled, err := blocks.IsExecutionEnabled(verifyingState, body)
	if err != nil {
		return err
	}
	if !executionEnabled {
		return nil
	}

	t, err := slots.StartTime(verifyingState.GenesisTime(), blk.Slot())
	if err != nil {
		return err
	}
	payload, err := body.Execution()
	if err != nil {
		return err
	}
	if payload == nil || payload.IsNil() {
		return errors.New("execution payload is nil")
	}
	if payload.Timestamp() != uint64(t.Unix()) {
		return errors.New("incorrect timestamp")
	}

	isParentOptimistic, err := s.cfg.chain.IsOptimisticForRoot(ctx, blk.ParentRoot())
	if err != nil {
		return err
	}
	if isParentOptimistic {
		return ErrOptimisticParent
	}
	return nil
}

// isExpectedProposer returns true if the head state's proposer lookahead expects the block's proposer at the block's slot.
func (s *Service) isExpectedProposer(ctx context.Context, blk interfaces.ReadOnlySignedBeaconBlock) bool {
	headState, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil || headState.Version() < version.Fulu {
		return false
	}

	// The lookahead covers only the current and the next epochs of the head state.
	slot := blk.Block().Slot()
	epoch, headEpoch := slots.ToEpoch(slot), slots.ToEpoch(headState.Slot())
	if epoch != headEpoch && epoch != headEpoch+1 {
		return false
	}

	proposer, err := helpers.BeaconProposerIndexAtSlot(ctx, headState, slot)
	return err == nil && proposer == blk.Block().ProposerIndex()
}

// Verifies the signature of the pending block with respect to the current head state.
func (s *Service) verifyPendingBlockSignature(ctx context.Context, pid peer.ID, blk interfaces.ReadOnlySignedBeaconBlock, blkRoot [32]byte) (pubsub.ValidationResult, error) {
	roState, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	// Ignore block in the event of non-existent proposer.
	_, err = roState.ValidatorAtIndexReadOnly(blk.Block().ProposerIndex())
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	if err := blocks.VerifyBlockSignatureUsingCurrentFork(roState, blk, blkRoot); err != nil {
		if errors.Is(err, blocks.ErrInvalidSignature) {
			s.downscorePeer(pid, "invalidBlockSignature")
		}
		return pubsub.ValidationReject, err
	}
	return pubsub.ValidationAccept, nil
}

// Returns true if the block is not the first block proposed for the proposer for the slot.
func (s *Service) hasSeenBlockIndexSlot(slot primitives.Slot, proposerIdx primitives.ValidatorIndex) bool {
	s.seenBlockLock.RLock()
	defer s.seenBlockLock.RUnlock()
	b := append(bytesutil.Bytes32(uint64(slot)), bytesutil.Bytes32(uint64(proposerIdx))...)
	_, seen := s.seenBlockCache.Get(string(b))
	return seen
}

// Set block proposer index and slot as seen for incoming blocks.
func (s *Service) setSeenBlockIndexSlot(slot primitives.Slot, proposerIdx primitives.ValidatorIndex) {
	s.seenBlockLock.Lock()
	defer s.seenBlockLock.Unlock()
	b := append(bytesutil.Bytes32(uint64(slot)), bytesutil.Bytes32(uint64(proposerIdx))...)
	s.seenBlockCache.Add(string(b), true)
}

// badBlockReason records why a block is in the bad block cache.
type badBlockReason uint8

const (
	// badBlockInvalid marks a block that failed validation.
	badBlockInvalid badBlockReason = iota
	// badBlockInvalidPayload marks a block whose execution payload, or the payload of one of its ancestors, the
	// execution engine found INVALID.
	badBlockInvalidPayload
)

// Returns true if the block is marked as a bad block.
func (s *Service) hasBadBlock(root [32]byte) bool {
	if features.BlacklistedBlock(root) {
		return true
	}
	s.badBlockLock.RLock()
	defer s.badBlockLock.RUnlock()
	_, seen := s.badBlockCache.Get(string(root[:]))
	return seen
}

// Returns true if the payload for the given block root is marked as bad.
func (s *Service) hasBadPayload(root [32]byte) bool {
	s.badPayloadLock.RLock()
	defer s.badPayloadLock.RUnlock()
	_, seen := s.badPayloadCache.Get(string(root[:]))
	return seen
}

// Set bad payload in the cache.
func (s *Service) setBadPayload(ctx context.Context, root [32]byte) {
	s.badPayloadLock.Lock()
	defer s.badPayloadLock.Unlock()
	if ctx.Err() != nil {
		return
	}
	log.WithField("root", fmt.Sprintf("%#x", root)).Debug("Inserting in invalid payload cache")
	s.badPayloadCache.Add(string(root[:]), true)
}

// Returns true if the block is marked as bad because the execution engine found its payload, or the payload of one
// of its ancestors, INVALID.
func (s *Service) hasInvalidPayloadBlock(root [32]byte) bool {
	s.badBlockLock.RLock()
	defer s.badBlockLock.RUnlock()
	reason, seen := s.badBlockCache.Get(string(root[:]))
	return seen && reason == badBlockInvalidPayload
}

// Set bad block in the cache.
func (s *Service) setBadBlock(ctx context.Context, root [32]byte) {
	s.addBadBlock(ctx, root, badBlockInvalid)
}

// Set bad block in the cache, because the execution engine found its payload, or the payload of one of its
// ancestors, INVALID.
func (s *Service) setInvalidPayloadBlock(ctx context.Context, root [32]byte) {
	s.addBadBlock(ctx, root, badBlockInvalidPayload)
}

func (s *Service) addBadBlock(ctx context.Context, root [32]byte, reason badBlockReason) {
	s.badBlockLock.Lock()
	defer s.badBlockLock.Unlock()
	if ctx.Err() != nil { // Do not mark block as bad if it was due to context error.
		return
	}
	log.WithField("root", fmt.Sprintf("%#x", root)).Debug("Inserting in invalid block cache")
	s.badBlockCache.Add(string(root[:]), reason)
}

// This captures metrics for block arrival time by subtracts slot start time.
func captureArrivalTimeMetric(genesis time.Time, currentSlot primitives.Slot) error {
	startTime, err := slots.StartTime(genesis, currentSlot)
	if err != nil {
		return err
	}
	ms := prysmTime.Now().Sub(startTime) / time.Millisecond
	arrivalBlockPropagationHistogram.Observe(float64(ms))
	arrivalBlockPropagationGauge.Set(float64(ms))

	return nil
}

func getBlockFields(b interfaces.ReadOnlySignedBeaconBlock) logrus.Fields {
	if consensusblocks.BeaconBlockIsNil(b) != nil {
		return logrus.Fields{}
	}
	graffiti := b.Block().Body().Graffiti()
	return logrus.Fields{
		"slot":          b.Block().Slot(),
		"proposerIndex": b.Block().ProposerIndex(),
		"graffiti":      string(graffiti[:]),
		"version":       b.Block().Version(),
	}
}

// detectAndBroadcastEquivocation checks if the given block is an equivocating block by comparing it with
// the head block. If the blocks are from the same slot and proposer but have different signatures,
// it creates and broadcasts a proposer slashing object after verification.
func (s *Service) detectAndBroadcastEquivocation(ctx context.Context, blk interfaces.ReadOnlySignedBeaconBlock, receivedTime time.Time) error {
	slot := blk.Block().Slot()
	proposerIndex := blk.Block().ProposerIndex()

	// Get head block for comparison
	headBlock, err := s.cfg.chain.HeadBlock(ctx)
	if err != nil {
		return errors.Wrap(err, "could not get head block")
	}

	// Only proceed if this block is from same slot and proposer as head
	if headBlock.Block().Slot() != slot || headBlock.Block().ProposerIndex() != proposerIndex {
		return nil
	}

	// Compare signatures
	sig1 := blk.Signature()
	sig2 := headBlock.Signature()

	// If signatures match, these are the same block
	if sig1 == sig2 {
		return nil
	}

	// Extract headers for slashing
	header1, err := blk.Header()
	if err != nil {
		return errors.Wrap(err, "could not get header from new block")
	}
	header2, err := headBlock.Header()
	if err != nil {
		return errors.Wrap(err, "could not get header from head block")
	}

	slashing := &ethpb.ProposerSlashing{
		Header_1: header1,
		Header_2: header2,
	}

	// Get state for verification
	headState, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil {
		return errors.Wrap(err, "could not get head state")
	}

	// Verify the slashing against current state
	if err := blocks.VerifyProposerSlashing(headState, slashing); err != nil {
		if errors.Is(err, blocks.ErrCouldNotVerifyBlockHeader) {
			return errors.Wrap(ErrSlashingSignatureFailure, err.Error())
		}
		return errors.Wrap(err, "could not verify proposer slashing")
	}

	if features.Get().TrackEquivocations {
		root, err := blk.Block().HashTreeRoot()
		if err != nil {
			return errors.Wrap(err, "could not compute block root")
		}
		s.recordEarlyEquivocation(slot, proposerIndex, root, receivedTime)
	}

	// Broadcast if verification passes
	if !features.Get().DisableBroadcastSlashings {
		if err := s.cfg.p2p.Broadcast(ctx, slashing); err != nil {
			return errors.Wrap(err, "could not broadcast slashing object")
		}
	}

	// Insert into slashing pool
	if err := s.cfg.slashingPool.InsertProposerSlashing(ctx, headState, slashing); err != nil {
		return errors.Wrap(err, "could not insert proposer slashing into pool")
	}

	return nil
}

func (s *Service) recordEarlyEquivocation(slot primitives.Slot, proposer primitives.ValidatorIndex, root [32]byte, receivedTime time.Time) {
	slotStart, err := slots.StartTime(s.cfg.clock.GenesisTime(), slot)
	if err != nil {
		return
	}
	cfg := params.BeaconConfig()
	deadline := slotStart.Add(cfg.SlotComponentDuration(cfg.EquivocationEarlyDueBPS))
	if receivedTime.Before(slotStart) || !receivedTime.Before(deadline) {
		return
	}
	s.cfg.chain.RecordBlockForEquivocation(slot, proposer, root)
}
