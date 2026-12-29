package sync

import (
	"context"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/slice"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/sirupsen/logrus"
)

const (
	reconstructionQuietPeriod = 150 * time.Millisecond // Time without any new column before reconstructing.
	reconstructionMaxJitter   = 100 * time.Millisecond // Maximum random time added to the quiet period, to desynchronize nodes.
	reconstructionMarginBPS   = primitives.BP(1667)    // Part of the slot kept to reconstruct and reseed before the attestation deadline (2 s for 12 s slots).
)

// processDataColumnSidecarsFromReconstruction waits until no new column is stored for the block of the given sidecar,
// then reconstructs the missing columns, and broadcasts and receives the sampled ones not seen yet.
// It does nothing if reconstruction is impossible or not needed. Concurrent calls for the same block share one execution.
// https://github.com/ethereum/consensus-specs/blob/master/specs/fulu/das-core.md#reconstruction-and-cross-seeding
func (s *Service) processDataColumnSidecarsFromReconstruction(ctx context.Context, sidecar blocks.VerifiedRODataColumn) error {
	key := fmt.Sprintf("%#x", sidecar.BlockRoot())
	if _, err, _ := s.reconstructionSingleFlight.Do(key, func() (any, error) {
		root := sidecar.BlockRoot()
		slot := sidecar.Slot()
		isGloas := sidecar.IsGloas()

		// Gloas sidecars don't carry a proposer index. It is only used downstream for the
		// pre-Gloas seen-cache key and for logging.
		var proposerIndex primitives.ValidatorIndex
		if !isGloas {
			var err error
			if proposerIndex, err = sidecar.ProposerIndex(); err != nil {
				return nil, err
			}
		}

		// Return early if reconstruction is not needed.
		shouldReconstruct, err := s.shouldReconstruct(root)
		if err != nil {
			return nil, fmt.Errorf("should reconstruct: %w", err)
		}
		if !shouldReconstruct {
			return nil, nil
		}

		// Give the missing columns a chance to arrive over the network.
		if err := s.waitForQuietColumns(ctx, root, slot, isGloas); err != nil {
			// Return early if the context was canceled during the waiting time.
			if ctx.Err() != nil {
				return nil, nil
			}

			return nil, fmt.Errorf("wait for quiet columns: %w", err)
		}

		// Return early if reconstruction is not needed anymore.
		shouldReconstruct, err = s.shouldReconstruct(root)
		if err != nil {
			return nil, fmt.Errorf("should reconstruct: %w", err)
		}
		if !shouldReconstruct {
			return nil, nil
		}

		s.reconstructDataColumnSidecars(ctx, root, slot, proposerIndex, isGloas)

		return nil, nil
	}); err != nil {
		return err
	}

	return nil
}

// reconstructDataColumnSidecars reconstructs all the data column sidecars for the given block root from the stored ones,
// then broadcasts and receives the ones we sample and have not seen yet. Errors are logged.
func (s *Service) reconstructDataColumnSidecars(
	ctx context.Context,
	root [fieldparams.RootLength]byte,
	slot primitives.Slot,
	proposerIndex primitives.ValidatorIndex,
	isGloas bool,
) {
	// Load all the stored data column sidecars for this root.
	verifiedSidecars, err := s.cfg.dataColumnStorage.Get(root, nil)
	if err != nil {
		log.WithError(err).Error("Failed to get data column sidecars")
		return
	}

	// Reconstruct all the data column sidecars.
	startTime := time.Now()
	reconstructedSidecars, err := peerdas.ReconstructDataColumnSidecars(verifiedSidecars)
	if err != nil {
		log.WithError(err).Error("Failed to reconstruct data column sidecars")
		return
	}

	duration := time.Since(startTime)
	dataColumnReconstructionHistogram.Observe(float64(duration.Milliseconds()))
	if len(reconstructedSidecars) < len(verifiedSidecars) {
		log.WithFields(logrus.Fields{
			"reconstructedSidecars": len(reconstructedSidecars),
			"verifiedSidecars":      len(verifiedSidecars),
		}).Error("More verified sidecars than reconstructed sidecars")
		return
	}

	dataColumnReconstructionCounter.Add(float64(len(reconstructedSidecars) - len(verifiedSidecars)))

	// Retrieve indices of data column sidecars to sample.
	columnIndicesToSample, err := s.columnIndicesToSample()
	if err != nil {
		log.WithError(err).Error("Failed to get column indices to sample")
		return
	}

	isPartialEnabled := s.cfg.p2p.PartialColumnBroadcaster() != nil

	if isGloas && isPartialEnabled {
		if err := s.setBidCommitments(ctx, root, reconstructedSidecars); err != nil {
			log.WithError(err).Error("Failed to get bid commitments for reconstructed Gloas columns; skipping partial broadcast")
			isPartialEnabled = false
		}
	}

	unseenIndices, err := s.broadcastAndReceiveUnseenDataColumnSidecars(ctx, slot, proposerIndex, columnIndicesToSample, reconstructedSidecars, isPartialEnabled)
	if err != nil {
		log.WithError(err).Error("Failed to broadcast and receive unseen data column sidecars")
		return
	}

	if len(unseenIndices) == 0 {
		return
	}

	fields := logrus.Fields{
		"root":     bytesutil.ShortRoot(root[:]),
		"slot":     slot,
		"count":    len(unseenIndices),
		"indices":  slice.SortedPrettySliceFromMap(unseenIndices),
		"duration": duration,
	}

	// Gloas sidecars have no proposer index; only log it for pre-Gloas.
	if !isGloas {
		fields["proposerIndex"] = proposerIndex
	}

	log.WithFields(fields).Debug("Reconstructed data column sidecars")
}

// setBidCommitments sets, on all the given sidecars, the bid KZG commitments of the block with the given root.
func (s *Service) setBidCommitments(ctx context.Context, root [fieldparams.RootLength]byte, sidecars []blocks.VerifiedRODataColumn) error {
	commitments, err := s.bidCommitmentsForRoot(ctx, root)
	if err != nil {
		return fmt.Errorf("bid commitments for root: %w", err)
	}

	for i := range sidecars {
		sidecars[i].SetBidCommitments(commitments)
	}

	return nil
}

// shouldReconstruct returns true if we should attempt to reconstruct the data columns for the given block root.
func (s *Service) shouldReconstruct(root [fieldparams.RootLength]byte) (bool, error) {
	// If we do not store enough columns, reconstruction is impossible.
	// If we store all the columns, reconstruction is unnecessary.
	summary := s.cfg.dataColumnStorage.Summary(root)
	storedColumnsCount := summary.Count()
	if storedColumnsCount < peerdas.MinimumColumnCountToReconstruct() || storedColumnsCount == fieldparams.NumberOfColumns {
		return false, nil
	}

	columnIndicesToSample, err := s.columnIndicesToSample()
	if err != nil {
		return false, fmt.Errorf("column indices to sample: %w", err)
	}

	// Reconstruct only if at least one column we sample is missing.
	return !summary.AllAvailable(columnIndicesToSample), nil
}

// waitForQuietColumns blocks until no new column is stored for the given block root during a quiet period.
// It always waits for one quiet period. New columns extend the wait, but not after the reconstruction deadline of the slot.
// As the count of stored columns is only checked at the end of each period, up to two periods can elapse after the last column.
func (s *Service) waitForQuietColumns(ctx context.Context, root [fieldparams.RootLength]byte, slot primitives.Slot, isGloas bool) error {
	deadline, err := s.reconstructionDeadline(slot, isGloas)
	if err != nil {
		return fmt.Errorf("reconstruction deadline: %w", err)
	}

	quietPeriod := s.randomQuietPeriod()

	for waitingTime := quietPeriod; waitingTime > 0; waitingTime = min(quietPeriod, time.Until(deadline)) {
		initialCount := s.cfg.dataColumnStorage.Summary(root).Count()

		select {
		case <-time.After(waitingTime):
		case <-ctx.Done():
			return ctx.Err()
		}

		if s.cfg.dataColumnStorage.Summary(root).Count() == initialCount {
			return nil
		}
	}

	return nil
}

// reconstructionDeadline returns the time `reconstructionMarginBPS` before the attestation deadline of the given slot,
// or before its payload attestation deadline if `isGloas` is true.
func (s *Service) reconstructionDeadline(slot primitives.Slot, isGloas bool) (time.Time, error) {
	slotStartTime, err := slots.StartTime(s.cfg.clock.GenesisTime(), slot)
	if err != nil {
		return time.Time{}, fmt.Errorf("slot start time: %w", err)
	}

	cfg := params.BeaconConfig()
	dueBPS := cfg.AttestationDueBPS

	// From Gloas, columns are published with the payload, later in the slot, instead of with the block.
	if isGloas {
		dueBPS = cfg.PayloadAttestationDueBPS
	}

	timeIntoSlot := cfg.SlotComponentDuration(dueBPS) - cfg.SlotComponentDuration(reconstructionMarginBPS)
	return slotStartTime.Add(timeIntoSlot), nil
}

// randomQuietPeriod returns the quiet period, plus a random jitter.
func (s *Service) randomQuietPeriod() time.Duration {
	jitter := s.reconstructionRandGen.Float64() * float64(reconstructionMaxJitter)
	return reconstructionQuietPeriod + time.Duration(jitter)
}
