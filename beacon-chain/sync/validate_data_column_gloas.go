package sync

import (
	"context"
	"fmt"
	"strings"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	statefeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/logging"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// maxPendingGloasRoots caps the number of distinct block roots in the pending queue.
const maxPendingGloasRoots = 8

type pendingColumnEntry struct {
	sidecar *ethpb.DataColumnSidecarGloas
	peer    peer.ID
}

type pendingGloasEntry struct {
	slot    primitives.Slot
	columns [fieldparams.NumberOfColumns]*pendingColumnEntry
}

func (s *Service) validateDataColumnGloas(
	ctx context.Context,
	pid peer.ID,
	msg *pubsub.Message,
	roDataColumn blocks.RODataColumn,
	dataColumnSidecarSubTopic string,
) (blocks.VerifiedRODataColumn, error) {
	// data_column_sidecar_{subnet_id}
	// [Modified in Gloas:EIP7732]
	//
	// [REJECT] The sidecar is for the correct subnet.
	actualSubnet := peerdas.ComputeSubnetForDataColumnSidecar(roDataColumn.Index())
	expectedSubTopic := fmt.Sprintf(dataColumnSidecarSubTopic, actualSubnet)
	if msg.Topic == nil || !strings.Contains(*msg.Topic+"/", expectedSubTopic) {
		return blocks.VerifiedRODataColumn{}, errors.New("gloas data column on wrong subnet")
	}

	// [IGNORE] The sidecar is from a slot greater than the latest finalized slot.
	if s.cfg.chain != nil {
		if err := s.gloasColumnAfterFinalizedSlot(roDataColumn.Slot()); err != nil {
			return blocks.VerifiedRODataColumn{}, ignoreValidation(err)
		}
	}

	// [IGNORE] A valid block for the sidecar's slot has been seen (via gossip or non-gossip sources).
	// If not yet seen, a client MUST queue the sidecar for deferred validation and possible processing once
	// the block is received or retrieved.
	if s.cfg.chain == nil || !s.cfg.chain.HasBlock(ctx, roDataColumn.BlockRoot()) {
		// The slot is attacker controlled, a far-future slot would make the queued entry unprunable.
		if err := s.gloasColumnNotFromFutureSlot(roDataColumn.Slot()); err != nil {
			return blocks.VerifiedRODataColumn{}, ignoreValidation(err)
		}
		if err := s.queuePendingGloasColumn(roDataColumn, pid); err != nil {
			return blocks.VerifiedRODataColumn{}, err
		}
		return blocks.VerifiedRODataColumn{}, ignoreValidation(errors.New("gloas data column block not yet seen"))
	}

	block, err := s.cfg.beaconDB.Block(ctx, roDataColumn.BlockRoot())
	if err != nil {
		return blocks.VerifiedRODataColumn{}, ignoreValidation(err)
	}
	// A seen block may live in the init-sync cache but not yet in the DB, so Block can return (nil, nil).
	if err := blocks.BeaconBlockIsNil(block); err != nil {
		return blocks.VerifiedRODataColumn{}, ignoreValidation(err)
	}
	verifier := verification.NewGloasDataColumnVerifier(roDataColumn, block.Block(), verification.GossipDataColumnSidecarRequirementsGloas)
	verifier.SatisfyRequirement(verification.RequireBlockSeenGloas)

	// [REJECT] The sidecar's slot matches the slot of the block with root beacon_block_root.
	if err := verifier.VerifyDataColumnSidecarSlotMatchesBlockGloas(); err != nil {
		return blocks.VerifiedRODataColumn{}, errors.Wrap(err, "gloas data column validation")
	}

	// [REJECT] The sidecar is valid as verified by verify_data_column_sidecar(sidecar, bid.blob_kzg_commitments).
	if err := verifier.VerifyDataColumnSidecarGloas(); err != nil {
		return blocks.VerifiedRODataColumn{}, errors.Wrap(err, "gloas data column validation")
	}

	// [REJECT] The sidecar is for the correct subnet -- i.e.
	// compute_subnet_for_data_column_sidecar(sidecar.index) == subnet_id.
	if err := verifier.CorrectSubnet(dataColumnSidecarSubTopic, []string{*msg.Topic}); err != nil {
		return blocks.VerifiedRODataColumn{}, errors.Wrap(err, "gloas data column validation")
	}

	// [REJECT] The sidecar's column data is valid as verified by
	// verify_data_column_sidecar_kzg_proofs(sidecar, bid.blob_kzg_commitments).
	if err := verifier.VerifyDataColumnSidecarKzgProofsGloas(); err != nil {
		return blocks.VerifiedRODataColumn{}, errors.Wrap(err, "gloas data column validation")
	}

	// [IGNORE] The sidecar is the first sidecar for the tuple
	// (sidecar.beacon_block_root, sidecar.index) with valid kzg proof.
	//
	// Note: If the sidecar fails deferred validation, its forwarding peers MUST be downscored
	// retroactively. If validation succeeds, the client MUST re-broadcast the sidecar.
	if s.hasSeenDataColumnRootIndex(roDataColumn.BlockRoot(), roDataColumn.Index()) {
		return blocks.VerifiedRODataColumn{}, ignoreValidation(errors.New("data column sidecar already seen for block root"))
	}
	verifier.SatisfyRequirement(verification.RequireNotSeenGloas)

	verifiedRODataColumn, err := verifier.VerifiedRODataColumn()
	if err != nil {
		log.WithError(err).WithFields(logging.DataColumnFields(roDataColumn)).Error("Failed to get verified gloas data columns")
		return blocks.VerifiedRODataColumn{}, ignoreValidation(err)
	}

	commitments, err := block.Block().Body().BlobKzgCommitments()
	if err != nil {
		return blocks.VerifiedRODataColumn{}, ignoreValidation(errors.Wrap(err, "get bid blob kzg commitments"))
	}
	verifiedRODataColumn.SetBidCommitments(commitments)

	s.setSeenDataColumnRootIndex(verifiedRODataColumn.BlockRoot(), verifiedRODataColumn.Index(), verifiedRODataColumn.Slot())
	return verifiedRODataColumn, nil
}

func (s *Service) hasSeenDataColumnRootIndex(root [fieldparams.RootLength]byte, index uint64) bool {
	key := computeRootIndexCacheKey(root, index)
	_, seen := s.seenDataColumnCache.Get(key)
	return seen
}

func (s *Service) setSeenDataColumnRootIndex(root [fieldparams.RootLength]byte, index uint64, slot primitives.Slot) {
	key := computeRootIndexCacheKey(root, index)
	s.seenDataColumnCache.Add(slot, key, true)
}

// hasSeenDataColumn reports whether the sidecar identity has been seen. Gloas sidecars are keyed
// by (block root, index); pre-Gloas sidecars by (slot, proposer index, index).
func (s *Service) hasSeenDataColumn(isGloas bool, root [fieldparams.RootLength]byte, slot primitives.Slot, proposerIndex primitives.ValidatorIndex, index uint64) bool {
	if isGloas {
		return s.hasSeenDataColumnRootIndex(root, index)
	}
	return s.hasSeenDataColumnIndex(slot, proposerIndex, index)
}

// queuePendingGloasColumn returns a non-nil error for malformed sidecars (the caller propagates it as ValidationReject).
func (s *Service) queuePendingGloasColumn(roCol blocks.RODataColumn, pid peer.ID) error {
	dc := roCol.DataColumnSidecarGloas()
	if dc == nil {
		return errors.New("nil gloas data column sidecar")
	}
	cells := len(dc.Column)
	if cells == 0 || len(dc.KzgProofs) != cells {
		return errors.Errorf("gloas data column length mismatch: cells=%d proofs=%d", cells, len(dc.KzgProofs))
	}
	cfg := params.BeaconConfig()
	currentEpoch := slots.ToEpoch(s.cfg.clock.CurrentSlot())
	if cells > max(cfg.MaxBlobsPerBlockAtEpoch(currentEpoch), cfg.MaxBlobsPerBlockAtEpoch(currentEpoch+1)) {
		return errors.Errorf("gloas data column cell count %d exceeds network blob limit", cells)
	}
	idx := roCol.Index()
	if idx >= fieldparams.NumberOfColumns {
		return errors.Errorf("gloas data column index %d out of range", idx)
	}

	root := roCol.BlockRoot()
	slot := roCol.Slot()

	s.pendingGloasColumnsLock.Lock()
	defer s.pendingGloasColumnsLock.Unlock()

	entry := s.pendingGloasColumns[root]
	if entry == nil {
		if len(s.pendingGloasColumns) >= maxPendingGloasRoots {
			return nil
		}
		entry = &pendingGloasEntry{slot: slot}
		s.pendingGloasColumns[root] = entry
	}

	if entry.columns[idx] != nil {
		return nil
	}
	entry.columns[idx] = &pendingColumnEntry{sidecar: dc, peer: pid}
	return nil
}

func (s *Service) gloasColumnAfterFinalizedSlot(slot primitives.Slot) error {
	finalized := s.cfg.chain.FinalizedCheckpt()
	if finalized == nil {
		return errors.New("nil finalized checkpoint")
	}
	finalizedSlot, err := slots.EpochStart(finalized.Epoch)
	if err != nil {
		return errors.Wrap(err, "finalized slot")
	}
	if slot <= finalizedSlot {
		return errors.Errorf("gloas data column slot %d is not after the finalized slot %d", slot, finalizedSlot)
	}
	return nil
}

func (s *Service) gloasColumnNotFromFutureSlot(slot primitives.Slot) error {
	if s.cfg.clock.CurrentSlot() == slot {
		return nil
	}
	earliestStart, err := s.cfg.clock.SlotStart(slot)
	if err != nil {
		return errors.Wrap(err, "slot start time")
	}
	earliestStart = earliestStart.Add(-params.BeaconConfig().MaximumGossipClockDisparityDuration())
	if s.cfg.clock.Now().Before(earliestStart) {
		return errors.Errorf("gloas data column slot %d is from a future slot", slot)
	}
	return nil
}

func (s *Service) processPendingGloasColumns(ctx context.Context, root [fieldparams.RootLength]byte, blk interfaces.ReadOnlySignedBeaconBlock) {
	if blk == nil || blk.IsNil() {
		return
	}

	s.pendingGloasColumnsLock.Lock()
	entry := s.pendingGloasColumns[root]
	delete(s.pendingGloasColumns, root)
	s.pendingGloasColumnsLock.Unlock()

	if entry == nil {
		return
	}

	commitments, err := blk.Block().Body().BlobKzgCommitments()
	if err != nil {
		log.WithError(err).WithField("root", bytesutil.ShortRoot(root[:])).Warning("Failed to get bid commitments for pending Gloas columns")
		return
	}

	// Count pending sidecars for pre-allocation.
	count := 0
	for _, pe := range entry.columns {
		if pe != nil {
			count++
		}
	}

	verified := make([]blocks.VerifiedRODataColumn, 0, count)
	var skipped int
	for _, pe := range entry.columns {
		if pe == nil {
			continue
		}
		roCol, err := blocks.NewRODataColumnGloasWithRoot(pe.sidecar, root)
		if err != nil {
			log.WithError(err).WithField("root", bytesutil.ShortRoot(root[:])).Error("Failed to wrap pending Gloas column")
			skipped++
			continue
		}
		roCol.SetBidCommitments(commitments)

		if s.hasSeenDataColumnRootIndex(root, roCol.Index()) {
			continue
		}

		verifier := verification.NewGloasDataColumnVerifier(roCol, blk.Block(), verification.PendingGloasColumnRequirements)

		if err := verifier.VerifyDataColumnSidecarSlotMatchesBlockGloas(); err != nil {
			skipped++
			s.downscorePeer(pe.peer, "pendingGloasColumnSlotMismatch", logrus.Fields{"error": err})
			continue
		}
		if err := verifier.VerifyDataColumnSidecarGloas(); err != nil {
			skipped++
			s.downscorePeer(pe.peer, "pendingGloasColumnInvalidSidecar", logrus.Fields{"error": err})
			continue
		}
		if err := verifier.VerifyDataColumnSidecarKzgProofsGloas(); err != nil {
			skipped++
			s.downscorePeer(pe.peer, "pendingGloasColumnInvalidKzgProof", logrus.Fields{"error": err})
			continue
		}

		v, err := verifier.VerifiedRODataColumn()
		if err != nil {
			log.WithError(err).WithField("root", bytesutil.ShortRoot(root[:])).Error("Failed to get verified pending Gloas column")
			skipped++
			continue
		}
		v.SetBidCommitments(commitments)

		s.setSeenDataColumnRootIndex(root, v.Index(), v.Slot())
		verified = append(verified, v)
	}

	if len(verified) > 0 {
		if err := s.cfg.dataColumnStorage.Save(verified); err != nil {
			log.WithError(err).WithField("root", bytesutil.ShortRoot(root[:])).Warning("Failed to save pending Gloas columns")
			return
		}

		var partials []blocks.PartialDataColumn
		if broadcaster := s.cfg.p2p.PartialColumnBroadcaster(); broadcaster != nil {
			partials = make([]blocks.PartialDataColumn, 0, len(verified))
			// bid commitments are already set above
			for _, v := range verified {
				pc, err := blocks.NewPartialDataColumnFromVerifiedRODataColumn(v)
				if err != nil {
					log.WithError(err).WithField("root", bytesutil.ShortRoot(root[:])).Warning("Failed to build pending Gloas partial column")
					continue
				}
				partials = append(partials, pc)
			}
		}

		if err := s.cfg.p2p.BroadcastDataColumnSidecars(ctx, verified, partials); err != nil {
			log.WithError(err).WithField("root", bytesutil.ShortRoot(root[:])).Warning("Failed to broadcast pending Gloas columns")
		}

		log.WithFields(logrus.Fields{
			"root":    bytesutil.ShortRoot(root[:]),
			"count":   len(verified),
			"skipped": skipped,
			"slot":    entry.slot,
		}).Debug("Processed pending Gloas data columns")
	}
}

func (s *Service) hasPendingGloasColumns(root [fieldparams.RootLength]byte) bool {
	s.pendingGloasColumnsLock.RLock()
	defer s.pendingGloasColumnsLock.RUnlock()
	_, ok := s.pendingGloasColumns[root]
	return ok
}

// processPendingGloasColumnsRoutine drains pending Gloas columns once their block
// is processed. Blocks we propose ourselves are imported via the RPC path and never
// re-enter the gossip/by-root ingest paths that drain the queue, so the columns peers
// gossip back to us (queued while the block was not yet seen) would otherwise be lost.
func (s *Service) processPendingGloasColumnsRoutine() {
	ch := make(chan *feed.Event, 1)
	sub := s.cfg.stateNotifier.StateFeed().Subscribe(ch)
	defer sub.Unsubscribe()

	for {
		select {
		case ev := <-ch:
			if ev.Type != statefeed.BlockProcessed {
				continue
			}
			data, ok := ev.Data.(*statefeed.BlockProcessedData)
			if !ok || data == nil || data.SignedBlock == nil || data.SignedBlock.IsNil() {
				continue
			}
			if data.SignedBlock.Version() < version.Gloas {
				continue
			}
			// Initial sync imports via the batch path (which also emits this event) and has
			// no gossip-queued columns; draining there would needlessly re-broadcast.
			if s.cfg.initialSync != nil && s.cfg.initialSync.Syncing() {
				continue
			}
			go s.processPendingGloasColumns(s.ctx, data.BlockRoot, data.SignedBlock)
		case <-sub.Err():
			return
		case <-s.ctx.Done():
			return
		}
	}
}

// prunePendingGloasColumns removes stale entries every slot.
func (s *Service) prunePendingGloasColumns() {
	clock, err := s.clockWaiter.WaitForClock(s.ctx)
	if err != nil {
		log.WithError(err).Error("Failed to receive clock for pending Gloas columns pruning routine")
		return
	}
	slotTicker := slots.NewSlotTicker(clock.GenesisTime(), params.BeaconConfig().SlotDuration())
	defer slotTicker.Done()
	for {
		select {
		case currentSlot := <-slotTicker.C():
			s.pruneStaleGloasColumns(currentSlot)
		case <-s.ctx.Done():
			return
		}
	}
}

func (s *Service) pruneStaleGloasColumns(currentSlot primitives.Slot) {
	s.pendingGloasColumnsLock.Lock()
	defer s.pendingGloasColumnsLock.Unlock()
	for r, e := range s.pendingGloasColumns {
		if e.slot+1 < currentSlot {
			delete(s.pendingGloasColumns, r)
		}
	}
}

func computeRootIndexCacheKey(root [fieldparams.RootLength]byte, index uint64) string {
	key := make([]byte, 0, fieldparams.RootLength+32)
	key = append(key, root[:]...)
	key = append(key, bytesutil.Bytes32(index)...)
	return string(key)
}
