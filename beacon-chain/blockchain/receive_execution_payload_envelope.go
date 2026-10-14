package blockchain

import (
	"context"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	statefeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	payloadattribute "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attribute"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	cltel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/cl"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/common"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
)

// ExecutionPayloadEnvelopeReceiver defines the methods for receiving execution payload envelopes.
type ExecutionPayloadEnvelopeReceiver interface {
	ReceiveExecutionPayloadEnvelope(context.Context, interfaces.ROSignedExecutionPayloadEnvelope) error
}

// ReceiveExecutionPayloadEnvelope processes a signed execution payload envelope for the Gloas fork.
func (s *Service) ReceiveExecutionPayloadEnvelope(ctx context.Context, signed interfaces.ROSignedExecutionPayloadEnvelope) (err error) {
	ctx, span := trace.StartSpan(ctx, "blockChain.ReceiveExecutionPayloadEnvelope")
	defer span.End()
	start := time.Now()

	var consensusInvalid bool
	defer func() {
		beaconExecutionPayloadEnvelopeProcessingDurationSeconds.Observe(time.Since(start).Seconds())
		if err != nil {
			if consensusInvalid || IsInvalidBlock(err) {
				beaconExecutionPayloadEnvelopeInvalidTotal.Inc()
			}
			return
		}
		beaconExecutionPayloadEnvelopeValidTotal.Inc()
	}()

	envelope, err := signed.Envelope()
	if err != nil {
		return errors.Wrap(err, "could not get envelope")
	}
	root := envelope.BeaconBlockRoot()

	err = s.payloadBeingSynced.set(root)
	if errors.Is(err, errBlockBeingSynced) {
		log.WithField("blockRoot", fmt.Sprintf("%#x", root)).Debug("Ignoring payload envelope currently being synced")
		return nil
	}
	defer s.payloadBeingSynced.unset(root)
	object := cltel.Envelope(envelope)
	imported := cltel.Import(ctx, object)
	defer func() { imported.Done(err, consensusInvalid || IsInvalidBlock(err)) }()

	blockState, err := s.getPayloadEnvelopePrestate(ctx, envelope)
	if err != nil {
		return err
	}

	var isValidPayload bool

	// EL Validation runs separately from consensus validation in different errgroup.
	elCtx, cancelEL := context.WithCancel(ctx)
	defer cancelEL()

	var elGroup errgroup.Group
	elGroup.Go(func() error {
		var elErr error
		isValidPayload, elErr = s.validateExecutionOnEnvelope(elCtx, blockState, envelope)
		return elErr
	})

	// Check data availability with consensus verification.
	availGroup, availCtx := errgroup.WithContext(ctx)
	availGroup.Go(func() error {
		if err := gloas.VerifyExecutionPayloadEnvelope(availCtx, blockState, signed); err != nil {
			consensusInvalid = true
			return err
		}
		s.recordPayloadArrival(root, envelope.Slot(), start)
		return nil
	})
	availGroup.Go(func() error {
		err := s.envelopeDataAvailable(availCtx, blockState, root, envelope.Slot())
		// Outside the retention period the columns are not looked at, which is no decision to report.
		if err != nil || params.WithinDAPeriod(slots.ToEpoch(envelope.Slot()), slots.ToEpoch(s.CurrentSlot())) {
			cltel.DataAvailability(ctx, object).Done(err, false)
		}
		return err
	})

	if err := availGroup.Wait(); err != nil {
		cancelEL()
		_ = elGroup.Wait()
		return err
	}

	// Persist the envelope before announcing its availability so that consumers of the
	// execution_payload_available event can immediately fetch it through the beacon API.
	if err := s.savePostPayload(ctx, signed); err != nil {
		cancelEL()
		_ = elGroup.Wait()
		imported.Fail("storage_error")
		return err
	}

	// execution_payload_available is emitted when an execution payload
	// and all data are available for payload attestation
	// without verifying the execution payload itself
	s.cfg.StateNotifier.StateFeed().Send(&feed.Event{
		Type: statefeed.ExecutionPayloadAvailable,
		Data: &statefeed.ExecutionPayloadAvailableData{
			Slot:      envelope.Slot(),
			BlockRoot: root,
		},
	})

	// Join EL validation group after firing availability event.
	if err := elGroup.Wait(); err != nil {
		if dErr := s.cfg.BeaconDB.DeleteExecutionPayloadEnvelope(ctx, root); dErr != nil {
			log.WithError(dErr).WithField("blockRoot", fmt.Sprintf("%#x", root)).Error("Could not delete execution payload envelope after failed execution validation")
		}
		return err
	}

	if err := s.InsertPayload(envelope); err != nil {
		return errors.Wrap(err, "could not insert payload into forkchoice")
	}

	if isValidPayload {
		s.cfg.ForkChoiceStore.Lock()
		if err := s.cfg.ForkChoiceStore.SetOptimisticToValid(ctx, root); err != nil {
			log.WithError(err).Error("Could not set optimistic to valid")
		}
		s.cfg.ForkChoiceStore.Unlock()
	}

	imported.Done(nil, false)

	// A revealed payload clears any recorded failure for this builder.
	s.cfg.BuilderCircuitBreaker.RecordSuccess(envelope.BuilderIndex())

	if err := s.postPayloadTasks(ctx, envelope, blockState); err != nil {
		return err
	}

	// execution_payload is emitted when an execution payload is successfully imported.
	s.cfg.StateNotifier.StateFeed().Send(&feed.Event{
		Type: statefeed.ExecutionPayloadProcessed,
		Data: &statefeed.ExecutionPayloadProcessedData{
			Slot:         envelope.Slot(),
			BuilderIndex: envelope.BuilderIndex(),
			BlockHash:    envelope.BlockHash(),
			BlockRoot:    root,
			Optimistic:   !isValidPayload,
		},
	})

	execution, err := envelope.Execution()
	if err != nil {
		log.WithError(err).Error("Could not get execution payload from envelope for logging")
		return nil
	}

	gasLimit, gasUsed := float64(execution.GasLimit()), float64(execution.GasUsed())

	payloadGasLimit.Set(gasLimit)
	payloadGasUsed.Set(gasUsed)

	fields := logrus.Fields{
		"slot":       envelope.Slot(),
		"blockRoot":  fmt.Sprintf("%#x", bytesutil.Trunc(root[:])),
		"blockHash":  fmt.Sprintf("%#x", bytesutil.Trunc(execution.BlockHash())),
		"parentHash": fmt.Sprintf("%#x", bytesutil.Trunc(execution.ParentHash())),
	}

	if gasLimit > 0 {
		fields["gasUtilized"] = fmt.Sprintf("%.2f%%", 100*gasUsed/gasLimit)
	}

	log.WithFields(fields).Info("Synced execution payload envelope")

	return nil
}

func (s *Service) envelopeDataAvailable(ctx context.Context, blockState state.BeaconState, root [32]byte, slot primitives.Slot) error {
	bid, err := blockState.LatestExecutionPayloadBid()
	if err != nil {
		return errors.Wrap(err, "could not get latest execution payload bid")
	}
	if bid == nil || len(bid.BlobKzgCommitments()) == 0 {
		return nil
	}
	// Outside the gossip window, check availability synchronously rather than blocking, fail if missing.
	if !s.canWaitForGossipSidecars(slot) {
		available, err := s.dataColumnsAvailableNow(ctx, root, slot)
		if err != nil {
			return errors.Wrap(err, "data availability check failed for payload envelope")
		}
		if !available {
			return errors.Errorf("data columns unavailable for payload envelope slot %d root %#x", slot, root)
		}
		return nil
	}
	if err := s.areDataColumnsAvailable(ctx, root, slot); err != nil {
		return errors.Wrap(err, "data availability check failed for payload envelope")
	}
	return nil
}

func (s *Service) setHeadFull(root [32]byte) interfaces.ReadOnlySignedBeaconBlock {
	s.headLock.Lock()
	defer s.headLock.Unlock()
	if s.head == nil || s.head.root != root {
		return nil
	}
	s.head.full = true
	return s.head.block
}

func (s *Service) postPayloadTasks(ctx context.Context, envelope interfaces.ROExecutionPayloadEnvelope, st state.BeaconState) error {
	if !s.inRegularSync() {
		return nil
	}
	root := envelope.BeaconBlockRoot()
	if headRoot, _ := s.HeadRootAndFull(); headRoot != root {
		return nil
	}
	proposingSlot := s.CurrentSlot() + 1
	if buildFull, reason := s.shouldBuildOnFull(st, root, proposingSlot); !buildFull {
		bh := envelope.BlockHash()
		log.WithFields(logrus.Fields{
			"blockRoot": fmt.Sprintf("%#x", bytesutil.Trunc(root[:])),
			"blockHash": fmt.Sprintf("%#x", bytesutil.Trunc(bh[:])),
			"slot":      envelope.Slot(),
			"reason":    reason,
		}).Debug("Not building on payload")
		return nil
	}
	headBlock := s.setHeadFull(root)
	if headBlock == nil {
		return nil
	}
	if err := s.notifyNewHeadV2Event(ctx, headBlock.Block().Slot(), headBlock.Block().StateRoot(), root, headBlock.Version(), true); err != nil {
		log.WithError(err).Error("Could not notify event feed of head_v2 payload update")
	}

	payload, err := envelope.Execution()
	if err != nil {
		return errors.Wrap(err, "could not get execution payload from envelope")
	}
	blockHash := bytesutil.ToBytes32(payload.BlockHash())
	attr := s.getPayloadAttribute(ctx, st, proposingSlot, root[:], true)
	go func() {
		pid, fcs, err := s.notifyForkchoiceUpdateGloas(s.ctx, blockHash, attr)
		if err != nil {
			log.WithError(err).Error("Could not notify forkchoice update")
			return
		}
		if !attr.IsEmpty() && pid != nil {
			var pId [8]byte
			copy(pId[:], pid[:])
			s.cfg.PayloadIDCache.Set(proposingSlot, root, true, pId)
			s.firePayloadAttributesEventForHead(root, proposingSlot, attr, blockHash[:], fcs)
		}
	}()
	return nil
}

func (s *Service) getPayloadEnvelopePrestate(ctx context.Context, envelope interfaces.ROExecutionPayloadEnvelope) (state.BeaconState, error) {
	ctx, span := trace.StartSpan(ctx, "blockChain.getPayloadEnvelopePrestate")
	defer span.End()

	root := envelope.BeaconBlockRoot()
	if !s.InForkchoice(root) {
		return nil, fmt.Errorf("beacon block root %#x not found in forkchoice", root)
	}
	if err := s.verifyBlkPreState(ctx, root); err != nil {
		return nil, errors.Wrap(err, "could not verify pre-state")
	}
	preState, err := s.cfg.StateGen.StateByRoot(ctx, root)
	if err != nil {
		return nil, errors.Wrap(err, "could not get pre-state by root")
	}
	if preState == nil || preState.IsNil() {
		return nil, fmt.Errorf("nil pre-state for beacon block root %#x", root)
	}
	return preState, nil
}

func (s *Service) callNewPayload(
	ctx context.Context,
	payload interfaces.ExecutionData,
	versionedHashes []common.Hash,
	parentRoot common.Hash,
	requests enginev1.ExecutionRequester,
	envelope interfaces.ROExecutionPayloadEnvelope,
) (bool, error) {
	slot := envelope.Slot()
	executed := cltel.Execution(ctx, cltel.Envelope(envelope))
	_, err := s.cfg.ExecutionEngineCaller.NewPayload(cltel.WithExecution(ctx, executed), payload, versionedHashes, &parentRoot, requests)
	executed.Returned(err, errors.Is(err, execution.ErrHTTPTimeout))
	if err == nil {
		newPayloadValidNodeCount.Inc()
		return true, nil
	}
	if errors.Is(err, execution.ErrAcceptedSyncingPayloadStatus) {
		newPayloadOptimisticNodeCount.Inc()
		log.WithFields(logrus.Fields{
			"slot":             slot,
			"payloadBlockHash": fmt.Sprintf("%#x", bytesutil.Trunc(payload.BlockHash())),
		}).Info("Called new payload with optimistic envelope")
		return false, nil
	}
	if errors.Is(err, execution.ErrInvalidPayloadStatus) {
		newPayloadInvalidNodeCount.Inc()
		return false, invalidBlock{error: ErrInvalidPayload}
	}
	return false, errors.WithMessage(ErrUndefinedExecutionEngineError, err.Error())
}

func (s *Service) notifyNewEnvelopeFromBlock(ctx context.Context, b blocks.ROBlock, envelope interfaces.ROExecutionPayloadEnvelope) (bool, error) {
	ctx, span := trace.StartSpan(ctx, "blockChain.notifyNewEnvelopeFromBlock")
	defer span.End()

	payload, err := envelope.Execution()
	if err != nil {
		return false, errors.Wrap(err, "could not get execution payload from envelope")
	}
	commitments, err := b.Block().Body().BlobKzgCommitments()
	if err != nil {
		return false, errors.Wrap(err, "could not get blob kzg commitments from block")
	}
	versionedHashes := make([]common.Hash, len(commitments))
	for i, c := range commitments {
		versionedHashes[i] = primitives.ConvertKzgCommitmentToVersionedHash(c)
	}
	return s.callNewPayload(ctx, payload, versionedHashes, common.Hash(envelope.ParentBeaconBlockRoot()), engineExecutionRequests(envelope), envelope)
}

// The returned boolean indicates whether the payload was valid or if it was accepted as syncing (optimistic).
func (s *Service) notifyNewEnvelope(ctx context.Context, st state.BeaconState, envelope interfaces.ROExecutionPayloadEnvelope) (bool, error) {
	ctx, span := trace.StartSpan(ctx, "blockChain.notifyNewEnvelope")
	defer span.End()

	payload, err := envelope.Execution()
	if err != nil {
		return false, errors.Wrap(err, "could not get execution payload from envelope")
	}
	latestBid, err := st.LatestExecutionPayloadBid()
	if err != nil {
		return false, errors.Wrap(err, "could not get latest execution payload bid")
	}
	var versionedHashes []common.Hash
	if latestBid != nil {
		commitments := latestBid.BlobKzgCommitments()
		versionedHashes = make([]common.Hash, len(commitments))
		for i, c := range commitments {
			versionedHashes[i] = primitives.ConvertKzgCommitmentToVersionedHash(c)
		}
	}
	return s.callNewPayload(ctx, payload, versionedHashes, common.Hash(envelope.ParentBeaconBlockRoot()), engineExecutionRequests(envelope), envelope)
}

func (s *Service) validateExecutionOnEnvelope(ctx context.Context, st state.BeaconState, envelope interfaces.ROExecutionPayloadEnvelope) (bool, error) {
	isValid, err := s.notifyNewEnvelope(ctx, st, envelope)
	if err == nil {
		return isValid, nil
	}

	blockRoot := envelope.BeaconBlockRoot()
	parentRoot := bytesutil.ToBytes32(st.LatestBlockHeader().ParentRoot)
	payload, payloadErr := envelope.Execution()
	if payloadErr != nil {
		return false, errors.Wrap(payloadErr, "could not get execution payload from envelope")
	}
	parentHash := bytesutil.ToBytes32(payload.ParentHash())

	s.cfg.ForkChoiceStore.Lock()
	defer s.cfg.ForkChoiceStore.Unlock()
	return false, s.handleInvalidExecutionError(ctx, err, blockRoot, parentRoot, parentHash)
}

func (s *Service) savePostPayload(ctx context.Context, signed interfaces.ROSignedExecutionPayloadEnvelope) error {
	ctx, span := trace.StartSpan(ctx, "blockChain.savePostPayload")
	defer span.End()

	if pqEnv, ok := signed.Proto().(*ethpb.SignedExecutionPayloadEnvelopePQ); ok {
		return s.cfg.BeaconDB.SaveExecutionPayloadEnvelopePQ(ctx, pqEnv)
	}
	protoEnv, ok := signed.Proto().(*ethpb.SignedExecutionPayloadEnvelope)
	if !ok {
		return errors.New("could not type assert signed envelope to proto")
	}
	return s.cfg.BeaconDB.SaveExecutionPayloadEnvelope(ctx, protoEnv)
}

func (s *Service) recordPayloadArrival(root [32]byte, slot primitives.Slot, arrivedAt time.Time) {
	slotStart, err := slots.StartTime(s.genesisTime, slot)
	if err != nil {
		return
	}
	cfg := params.BeaconConfig()
	due := slotStart.Add(cfg.SlotComponentDuration(cfg.PayloadDueBPS))
	s.payloadArrivals.record(root, slot, arrivedAt.Before(due))
}

// PayloadEarly reports whether the payload for root arrived early; second return is false when unknown.
func (s *Service) PayloadEarly(root [32]byte) (bool, bool) {
	return s.payloadArrivals.isEarly(root)
}

// DataAvailable reports whether all blob data committed to by the block at root is available now.
func (s *Service) DataAvailable(ctx context.Context, root [32]byte, slot primitives.Slot) (bool, error) {
	available, err := s.dataColumnsAvailableNow(ctx, root, slot)
	if err != nil {
		return false, errors.Wrap(err, "data columns available now")
	}
	if available {
		return true, nil
	}

	s.headLock.RLock()
	var b interfaces.ReadOnlySignedBeaconBlock
	if s.head != nil && s.head.root == root {
		b = s.head.block
	}
	s.headLock.RUnlock()
	if b == nil {
		b, err = s.getBlock(ctx, root)
		if err != nil {
			return false, errors.Wrap(err, "could not get block")
		}
	}
	bid, err := b.Block().Body().ExecutionPayloadBid()
	if err != nil {
		return false, errors.Wrap(err, "could not get execution payload bid from block")
	}
	return bid.BlobKzgCommitmentCount() == 0, nil
}

// notifyForkchoiceUpdateGloas takes the block hash directly because Gloas
// blocks don't carry an execution payload in the body.
func (s *Service) notifyForkchoiceUpdateGloas(ctx context.Context, blockHash [32]byte, attributes payloadattribute.Attributer) (*enginev1.PayloadIDBytes, *enginev1.ForkchoiceState, error) {
	ctx, span := trace.StartSpan(ctx, "blockChain.notifyForkchoiceUpdateGloas")
	defer span.End()

	// Regular sync uses the store's snapshot, a caller's head hash could be stale against newer checkpoints. Initial sync keeps batch updates.
	if s.inRegularSync() && s.goldilocks() != nil {
		s.cfg.ForkChoiceStore.Lock()
		defer s.cfg.ForkChoiceStore.Unlock()
		s.publishDecoupledHead(ctx, s.CurrentSlot()+1)
		return nil, nil, nil
	}
	s.cfg.ForkChoiceStore.RLock()
	finalizedHash := s.cfg.ForkChoiceStore.FinalizedPayloadBlockHash()
	safeHash := s.safeBlockHash()
	s.cfg.ForkChoiceStore.RUnlock()
	fcs := &enginev1.ForkchoiceState{
		HeadBlockHash:      blockHash[:],
		SafeBlockHash:      safeHash[:],
		FinalizedBlockHash: finalizedHash[:],
	}
	pid, _, err := s.forkchoiceUpdatedGloas(ctx, fcs, attributes)
	if err != nil {
		return nil, nil, err
	}
	return pid, fcs, nil
}

// SYNCING means accepted but unverified, the build may not have started.
func (s *Service) forkchoiceUpdatedGloas(ctx context.Context, fcs *enginev1.ForkchoiceState, attributes payloadattribute.Attributer) (*enginev1.PayloadIDBytes, bool, error) {
	if attributes == nil {
		attributes = payloadattribute.EmptyWithVersion(version.Gloas)
	}

	payloadID, lastValidHash, err := s.cfg.ExecutionEngineCaller.ForkchoiceUpdated(ctx, fcs, attributes)
	if err == nil {
		return payloadID, false, nil
	}

	switch {
	case errors.Is(err, execution.ErrAcceptedSyncingPayloadStatus):
		log.WithFields(logrus.Fields{
			"headBlockHash":             fmt.Sprintf("%#x", bytesutil.Trunc(fcs.HeadBlockHash)),
			"finalizedPayloadBlockHash": fmt.Sprintf("%#x", bytesutil.Trunc(fcs.FinalizedBlockHash)),
		}).Info("Called forkchoice updated with optimistic block (Gloas)")
		return payloadID, true, nil
	case errors.Is(err, execution.ErrInvalidPayloadStatus):
		if len(lastValidHash) == 0 {
			lastValidHash = defaultLatestValidHash
		}
		return nil, false, invalidBlock{
			error:         ErrInvalidPayload,
			lastValidHash: bytesutil.ToBytes32(lastValidHash),
		}
	default:
		return nil, false, errors.WithMessage(ErrUndefinedExecutionEngineError, err.Error())
	}
}
