package sync

import (
	"context"
	"fmt"
	"os"
	"path"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/slice"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/io/file"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/proto"
)

func (s *Service) beaconBlockSubscriber(ctx context.Context, msg proto.Message) error {
	signed, err := blocks.NewSignedBeaconBlock(msg)
	if err != nil {
		return err
	}
	if err := blocks.BeaconBlockIsNil(signed); err != nil {
		return err
	}

	s.setSeenBlockIndexSlot(signed.Block().Slot(), signed.Block().ProposerIndex())

	block := signed.Block()

	root, err := block.HashTreeRoot()
	if err != nil {
		return err
	}

	roBlock, err := blocks.NewROBlockWithRoot(signed, root)
	if err != nil {
		return errors.Wrap(err, "new ro block with root")
	}

	// Sidecar reconstruction runs in its own goroutine and outlives this handler, so
	// derive its context from the service context rather than the pubsub message ctx
	// (which is cancelled when the handler returns and would abort engine_getBlobs
	// mid-flight). Using the service ctx keeps the work bound to the service lifecycle
	// so it stops on shutdown, while the timeout prevents it leaking under load.
	go func() {
		// don't reuse the handler context as the handler can return before the below processing is complete
		sidecarCtx, cancel := context.WithTimeout(s.ctx, pubsubMessageTimeout)
		defer cancel()
		if err := s.processSidecarsFromExecutionFromBlock(sidecarCtx, roBlock); err != nil {
			log.WithError(err).WithFields(logrus.Fields{
				"root": bytesutil.ShortRoot(root[:]),
				"slot": block.Slot(),
			}).Error("Failed to process sidecars from execution from block")
		}
	}()

	if err := s.cfg.chain.ReceiveBlock(ctx, signed, root, nil); err != nil {
		if blockchain.IsInvalidBlock(err) {
			r := blockchain.InvalidBlockRoot(err)
			if r != [32]byte{} {
				s.setBadBlock(ctx, r) // Setting head block as bad.
			} else {
				saveInvalidBlockToTemp(signed)
				s.setBadBlock(ctx, root)
			}
		}
		// Set the returned invalid ancestors as bad.
		for _, root := range blockchain.InvalidAncestorRoots(err) {
			s.setBadBlock(ctx, root)
		}
		return err
	}

	if err := s.processPendingAttsForBlock(ctx, root); err != nil {
		return errors.Wrap(err, "process pending atts for block")
	}

	go s.processPendingPayloadEnvelope(s.ctx, root)

	s.processPendingGloasColumns(s.ctx, root, signed)
	go s.processPendingPayloadAttestation(s.ctx, root)

	return nil
}

// processSidecarsFromExecutionFromBlock retrieves (if available) sidecars data from the execution client,
// builds corresponding sidecars, save them to the storage, and broadcasts them over P2P if necessary.
func (s *Service) processSidecarsFromExecutionFromBlock(ctx context.Context, roBlock blocks.ROBlock) error {
	if roBlock.Version() >= version.Gloas {
		if err := s.processDataColumnSidecarsFromExecution(ctx, peerdas.PopulateFromBid(roBlock)); err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return errors.Wrap(err, "process data column sidecars from execution (bid)")
		}
		return nil
	}
	if roBlock.Version() >= version.Fulu {
		if err := s.processDataColumnSidecarsFromExecution(ctx, peerdas.PopulateFromBlock(roBlock)); err != nil {
			// Do not log if the context was cancelled on purpose.
			// (Still log other context errors such as deadlines exceeded).
			if errors.Is(err, context.Canceled) {
				return nil
			}

			return errors.Wrap(err, "process data column sidecars from execution")
		}

		return nil
	}

	if roBlock.Version() >= version.Deneb {
		s.processBlobSidecarsFromExecution(ctx, roBlock)
		return nil
	}

	return nil
}

// processBlobSidecarsFromExecution retrieves (if available) blob sidecars data from the execution client,
// builds corresponding sidecars, save them to the storage, and broadcasts them over P2P if necessary.
func (s *Service) processBlobSidecarsFromExecution(ctx context.Context, block interfaces.ReadOnlySignedBeaconBlock) {
	startTime, err := slots.StartTime(s.cfg.clock.GenesisTime(), block.Block().Slot())
	if err != nil {
		log.WithError(err).Error("Failed to convert slot to time")
	}

	blockRoot, err := block.Block().HashTreeRoot()
	if err != nil {
		log.WithError(err).Error("Failed to calculate block root")
		return
	}

	if s.cfg.blobStorage == nil {
		return
	}
	summary := s.cfg.blobStorage.Summary(blockRoot)
	cmts, err := block.Block().Body().BlobKzgCommitments()
	if err != nil {
		log.WithError(err).Error("Failed to read commitments from block")
		return
	}
	for i := range cmts {
		if summary.HasIndex(uint64(i)) {
			blobExistedInDBTotal.Inc()
		}
	}

	// Reconstruct blob sidecars from the EL
	blobSidecars, err := s.cfg.executionReconstructor.ReconstructBlobSidecars(ctx, block, blockRoot, summary.HasIndex)
	if err != nil {
		log.WithError(err).Error("Failed to reconstruct blob sidecars")
		return
	}
	if len(blobSidecars) == 0 {
		return
	}

	// Refresh indices as new blobs may have been added to the db
	summary = s.cfg.blobStorage.Summary(blockRoot)

	// Broadcast blob sidecars first than save them to the db
	for _, sidecar := range blobSidecars {
		// Don't broadcast the blob if it has appeared on disk.
		if summary.HasIndex(sidecar.Index) {
			continue
		}
		if err := s.cfg.p2p.BroadcastBlob(ctx, sidecar.Index, sidecar.BlobSidecar); err != nil {
			log.WithFields(blobFields(sidecar.ROBlob)).WithError(err).Error("Failed to broadcast blob sidecar")
		}
	}

	for _, sidecar := range blobSidecars {
		if summary.HasIndex(sidecar.Index) {
			continue
		}
		if err := s.subscribeBlob(ctx, sidecar); err != nil {
			log.WithFields(blobFields(sidecar.ROBlob)).WithError(err).Error("Failed to receive blob")
			continue
		}

		blobRecoveredFromELTotal.Inc()
		fields := blobFields(sidecar.ROBlob)
		fields["sinceSlotStartTime"] = s.cfg.clock.Now().Sub(startTime)
		log.WithFields(fields).Debug("Processed blob sidecar from EL")
	}
}

// processDataColumnSidecarsFromExecution retrieves (if available) data column sidecars data from the execution client,
// builds corresponding sidecars, save them to the storage, and broadcasts them over P2P if necessary.
func (s *Service) processDataColumnSidecarsFromExecution(ctx context.Context, source peerdas.ConstructionPopulator) error {
	key := fmt.Sprintf("%#x", source.Root())
	if _, err, _ := s.columnSidecarsExecSingleFlight.Do(key, func() (any, error) {
		const delay = 250 * time.Millisecond

		commitments, err := source.Commitments()
		if err != nil {
			return nil, errors.Wrap(err, "blob kzg commitments")
		}

		// Exit early if there are no commitments.
		if len(commitments) == 0 {
			return nil, nil
		}

		// Retrieve the indices of sidecars we should sample.
		columnIndicesToSample, err := s.columnIndicesToSample()
		if err != nil {
			return nil, errors.Wrap(err, "column indices to sample")
		}

		proposerIndex, err := source.ProposerIndex()
		if err != nil {
			return nil, errors.Wrap(err, "proposer index")
		}

		log := log.WithFields(logrus.Fields{
			"root":          bytesutil.ShortRoot(source.Root()),
			"slot":          source.Slot(),
			"proposerIndex": proposerIndex,
			"type":          source.Type(),
		})

		isPartialEnabled := s.cfg.p2p.PartialColumnBroadcaster() != nil

		isGloas := slots.ToEpoch(source.Slot()) >= params.BeaconConfig().GloasForkEpoch
		root := source.Root()

		var hasBlobsColumns []blocks.PartialDataColumn
		partialsPublished := false
		for iteration := uint64(0); ; /*no stop condition*/ iteration++ {
			log = log.WithField("iteration", iteration)

			// Exit early if all sidecars to sample have been seen.
			if s.haveAllSidecarsBeenSeen(isGloas, root, source.Slot(), proposerIndex, columnIndicesToSample) {
				if iteration > 0 {
					log.Debug("No data column sidecars constructed from the execution client")
				}

				return nil, nil
			}

			// Return if the context is done.
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}

			if iteration == 0 {
				dataColumnsRecoveredFromELAttempts.Inc()
				if isPartialEnabled {
					hasBlobsColumns, err = s.publishHasBlobsPartialColumns(ctx, source, columnIndicesToSample)
					if err != nil {
						log.WithError(err).WithField("hasBlobsColumns", len(hasBlobsColumns)).Error("Failed to publish HasBlobs partial columns")
					}
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
				}
			}

			// Try to reconstruct data column constructedSidecars from the execution client.
			constructedSidecars, partialColumns, err := s.cfg.executionReconstructor.ConstructDataColumnSidecars(ctx, source)
			if err != nil {
				return nil, errors.Wrap(err, "reconstruct data column sidecars")
			}

			count := len(partialColumns)
			constructedCount := uint64(len(constructedSidecars))

			// Boundary check: the EL returns either no sidecars or the full set.
			if constructedCount > 0 && constructedCount != fieldparams.NumberOfColumns {
				return nil, errors.Errorf("reconstruct data column sidecars returned %d sidecars, expected %d - should never happen", constructedCount, fieldparams.NumberOfColumns)
			}

			// Store the full set concurrently with the partial publishes below: the DA check never waits on
			// the partial broadcaster, and peers get our cells without waiting on the store.
			// Partial columns are published below for all sampled indices, so do not re-broadcast them here.
			var unseenIndices map[uint64]bool
			var store errgroup.Group
			store.Go(func() error {
				var err error
				unseenIndices, err = s.broadcastAndReceiveUnseenDataColumnSidecars(ctx, source.Slot(), proposerIndex, columnIndicesToSample, constructedSidecars, false)
				return errors.Wrap(err, "broadcast and receive unseen data column sidecars")
			})

			if isPartialEnabled && count > 0 {
				// Publish the partial column.
				// Note, the "partial column" may indeed be complete. We still
				// should publish to help our peers.
				if err := s.publishPartialColumns(ctx, columnIndicesToSample, partialColumns); err != nil {
					log.WithError(err).Error("Failed to publish partial columns")
				} else {
					partialsPublished = true
				}
				hasBlobsColumns = nil
			} else if isPartialEnabled && len(hasBlobsColumns) > 0 {
				// clear parts requests to request everything because `GetBlobsV3` failed to return any cells.
				for i := range hasBlobsColumns {
					hasBlobsColumns[i].ClearPartsRequests()
				}
				if err := s.publishPartialColumns(ctx, columnIndicesToSample, hasBlobsColumns); err != nil {
					log.WithError(err).Error("Failed to publish partial columns after clearing HasBlobs parts requests")
				} else {
					partialsPublished = true
					log.WithField("count", len(hasBlobsColumns)).Debug("Republished partial columns with HasBlobs parts requests cleared")
				}
				hasBlobsColumns = nil
			} else if isPartialEnabled && count == 0 && !partialsPublished {
				emptyColumns, err := emptyPartialColumnsRequestingAll(source, len(commitments))
				if err != nil {
					log.WithError(err).Error("Failed to construct empty partial columns")
				} else if err := s.publishPartialColumns(ctx, columnIndicesToSample, emptyColumns); err != nil {
					log.WithError(err).Error("Failed to publish empty partial columns")
				} else {
					partialsPublished = true
					log.WithField("commitments", len(commitments)).Debug("Published empty partial columns requesting all cells")
				}
			}

			if err := store.Wait(); err != nil {
				return nil, err
			}

			// No sidecars are retrieved from the EL, retry later
			if constructedCount > 0 {
				dataColumnsRecoveredFromELTotal.Inc()

				log.WithFields(logrus.Fields{
					"root":          bytesutil.ShortRoot(source.Root()),
					"slot":          source.Slot(),
					"proposerIndex": proposerIndex,
					"iteration":     iteration,
					"type":          source.Type(),
					"count":         len(unseenIndices),
					"indices":       slice.SortedPrettySliceFromMap(unseenIndices),
				}).Debug("Constructed data column sidecars from the execution client")

				return nil, nil
			}

			// Wait before retrying.
			time.Sleep(delay)
		}
	}); err != nil {
		return err
	}

	return nil
}

func emptyPartialColumnsRequestingAll(source peerdas.ConstructionPopulator, commitmentCount int) ([]blocks.PartialDataColumn, error) {
	included := bitfield.NewBitlist(uint64(commitmentCount))
	requests := bitfield.NewBitlist(uint64(commitmentCount)).Not()

	partialColumns, err := peerdas.PartialColumns(included, nil, nil, source)
	if err != nil {
		return nil, errors.Wrap(err, "construct partial columns")
	}
	for i := range partialColumns {
		if err := partialColumns[i].SetPartsRequests(requests); err != nil {
			return nil, errors.Wrap(err, "set parts requests")
		}
	}
	return partialColumns, nil
}

func (s *Service) publishHasBlobsPartialColumns(ctx context.Context, source peerdas.ConstructionPopulator, indices map[uint64]bool) ([]blocks.PartialDataColumn, error) {
	partialColumns, supported, err := s.cfg.executionReconstructor.ConstructPartialDataColumnSidecarsFromHasBlobs(ctx, source)
	if err != nil {
		return nil, errors.Wrap(err, "construct partial data column sidecars from has blobs")
	}
	if !supported || len(partialColumns) == 0 {
		return nil, nil
	}

	var requestedBlobs []int
	if requests, ok := partialColumns[0].PartsRequests(); ok {
		requestedBlobs = requests.BitIndices()
	}

	if err := s.publishPartialColumns(ctx, indices, partialColumns); err != nil {
		return partialColumns, errors.Wrap(err, "publish partial columns")
	}

	log.WithFields(logrus.Fields{
		"root":           bytesutil.ShortRoot(source.Root()),
		"slot":           source.Slot(),
		"count":          len(partialColumns),
		"requestedBlobs": requestedBlobs,
	}).Debug("Published HasBlobs partial columns ahead of GetBlobsV3")
	return partialColumns, nil
}

func (s *Service) publishPartialColumns(ctx context.Context, indices map[uint64]bool, partialColumns []blocks.PartialDataColumn) error {
	partialBroadcaster := s.cfg.p2p.PartialColumnBroadcaster()
	if partialBroadcaster == nil || len(partialColumns) == 0 {
		return nil
	}

	digest := s.currentForkDigest()

	err := partialBroadcaster.Publish(ctx, func(yield func(string, blocks.PartialDataColumn) bool) {
		for i := range uint64(len(partialColumns)) {
			if !indices[i] {
				continue
			}
			subnet := peerdas.ComputeSubnetForDataColumnSidecar(i)
			topic := fmt.Sprintf(p2p.DataColumnSubnetTopicFormat, digest, subnet) + s.cfg.p2p.Encoding().ProtocolSuffix()
			if !yield(topic, partialColumns[i]) {
				return
			}
		}
	})
	return errors.Wrap(err, "publish partial columns")
}

// broadcastAndReceiveUnseenDataColumnSidecars broadcasts and receives unseen data column sidecars.
func (s *Service) broadcastAndReceiveUnseenDataColumnSidecars(
	ctx context.Context,
	slot primitives.Slot,
	proposerIndex primitives.ValidatorIndex,
	neededIndices map[uint64]bool,
	sidecars []blocks.VerifiedRODataColumn,
	broadcastPartialColumns bool,
) (map[uint64]bool, error) {
	// Compute sidecars we need to broadcast and receive.
	unseenSidecars := make([]blocks.VerifiedRODataColumn, 0, len(sidecars))
	unseenIndices := make(map[uint64]bool, len(sidecars))
	for _, sidecar := range sidecars {
		// Skip data column sidecars we don't need.
		if !neededIndices[sidecar.Index()] {
			continue
		}

		// Skip already seen data column sidecars.
		if s.hasSeenDataColumn(sidecar.IsGloas(), sidecar.BlockRoot(), slot, proposerIndex, sidecar.Index()) {
			continue
		}

		unseenSidecars = append(unseenSidecars, sidecar)
		unseenIndices[sidecar.Index()] = true
	}

	// Exit early if there are no nothing to broadcast or receive.
	if len(unseenSidecars) == 0 {
		return nil, nil
	}

	var partialColumns []blocks.PartialDataColumn
	if broadcastPartialColumns {
		partialColumns = make([]blocks.PartialDataColumn, 0, len(unseenSidecars))
		for i := range unseenSidecars {
			partialColumn, err := blocks.NewPartialDataColumnFromVerifiedRODataColumn(unseenSidecars[i])
			if err != nil {
				// Skip a single bad column; do not abort broadcasting the rest.
				log.WithError(err).WithField("index", unseenSidecars[i].Index()).Error("Failed to create partial data column from verified RO data column")
				continue
			}

			partialColumns = append(partialColumns, partialColumn)
		}
	}

	// Broadcast all the data column sidecars we reconstructed but did not see via gossip (non blocking).
	if err := s.cfg.p2p.BroadcastDataColumnSidecars(ctx, unseenSidecars, partialColumns); err != nil {
		return nil, errors.Wrap(err, "broadcast data column sidecars")
	}

	// Receive data column sidecars.
	if err := s.receiveDataColumnSidecars(ctx, unseenSidecars); err != nil {
		return nil, errors.Wrap(err, "receive data column sidecars")
	}

	return unseenIndices, nil
}

// haveAllSidecarsBeenSeen checks if all sidecars for the given identity and data column indices have been seen.
func (s *Service) haveAllSidecarsBeenSeen(isGloas bool, root [fieldparams.RootLength]byte, slot primitives.Slot, proposerIndex primitives.ValidatorIndex, indices map[uint64]bool) bool {
	for index := range indices {
		if !s.hasSeenDataColumn(isGloas, root, slot, proposerIndex, index) {
			return false
		}
	}
	return true
}

// columnIndicesToSample returns the data column indices we should sample for the node.
func (s *Service) columnIndicesToSample() (map[uint64]bool, error) {
	// Retrieve our node ID.
	nodeID := s.cfg.p2p.NodeID()

	// Get the custody group sampling size for the node.
	custodyGroupCount, err := s.cfg.p2p.CustodyGroupCount(s.ctx)
	if err != nil {
		return nil, errors.Wrap(err, "custody group count")
	}

	// Compute the sampling size.
	// https://github.com/ethereum/consensus-specs/blob/master/specs/fulu/das-core.md#custody-sampling
	samplesPerSlot := params.BeaconConfig().SamplesPerSlot
	samplingSize := max(samplesPerSlot, custodyGroupCount)

	// Get the peer info for the node.
	peerInfo, _, err := peerdas.Info(nodeID, samplingSize)
	if err != nil {
		return nil, errors.Wrap(err, "peer info")
	}

	return peerInfo.CustodyColumns, nil
}

// WriteInvalidBlockToDisk as a block ssz. Writes to temp directory.
func saveInvalidBlockToTemp(block interfaces.ReadOnlySignedBeaconBlock) {
	if !features.Get().SaveInvalidBlock {
		return
	}
	filename := fmt.Sprintf("beacon_block_%d.ssz", block.Block().Slot())
	fp := path.Join(os.TempDir(), filename)
	log.Warnf("Writing invalid block to disk at %s", fp)
	enc, err := block.MarshalSSZ()
	if err != nil {
		log.WithError(err).Error("Failed to ssz encode block")
		return
	}
	if err := file.WriteFile(fp, enc); err != nil {
		log.WithError(err).Error("Failed to write to disk")
	}
}
