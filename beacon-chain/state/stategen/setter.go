package stategen

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/sirupsen/logrus"
)

// SaveState saves the state in the cache and/or DB.
func (s *State) SaveState(ctx context.Context, blockRoot [32]byte, st state.BeaconState) error {
	ctx, span := trace.StartSpan(ctx, "stateGen.SaveState")
	defer span.End()

	return s.saveStateByRoot(ctx, blockRoot, st)
}

// ForceCheckpoint initiates a cold state save of the given block root's state. This method does not update the
// "last archived state" but simply saves the specified state from the root argument into the DB.
//
// The name "Checkpoint" isn't referring to checkpoint in the sense of our consensus type, but checkpoint for our historical states.
func (s *State) ForceCheckpoint(ctx context.Context, blockRoot []byte) error {
	ctx, span := trace.StartSpan(ctx, "stateGen.ForceCheckpoint")
	defer span.End()

	root32 := bytesutil.ToBytes32(blockRoot)
	// Before the first finalized checkpoint, the finalized root is zero hash.
	// Return early if there hasn't been a finalized checkpoint.
	if root32 == params.BeaconConfig().ZeroHash {
		return nil
	}
	if !features.Get().EnableStateDiff && s.beaconDB.HasState(ctx, root32) {
		return nil
	}

	fs, err := s.loadStateByRoot(ctx, root32)
	if err != nil {
		return err
	}

	// The tree cannot accept a write above the archive walk's frontier, and this runs on every graceful
	// shutdown. Persist by root instead, which doubles as the resume point for the next boot.
	if s.ArchivePending() {
		store, ok := s.beaconDB.(archiveResumeSnapshotStore)
		if !ok {
			return nil
		}
		return store.SaveArchiveResumeSnapshot(ctx, fs, root32)
	}

	return s.beaconDB.SaveState(ctx, fs, root32)
}

// This saves a post beacon state. On the epoch boundary,
// it saves a full state. On an intermediate slot, it saves a back pointer to the
// nearest epoch boundary state.
func (s *State) saveStateByRoot(ctx context.Context, blockRoot [32]byte, st state.BeaconState) error {
	ctx, span := trace.StartSpan(ctx, "stateGen.saveStateByRoot")
	defer span.End()

	// Duration can't be 0 to prevent panic for division.
	duration := uint64(max(float64(s.saveHotStateDB.duration), 1))

	s.saveHotStateDB.lock.Lock()
	if s.saveHotStateDB.enabled && st.Slot().Mod(duration) == 0 {
		if features.Get().EnableStateDiff {
			saver, ok := s.beaconDB.(hotStateSnapshotSaver)
			if !ok {
				s.saveHotStateDB.lock.Unlock()
				return fmt.Errorf("hot state snapshot saver not supported")
			}
			if err := saver.SaveHotStateSnapshot(ctx, st, blockRoot); err != nil {
				s.saveHotStateDB.lock.Unlock()
				return err
			}

			log.WithFields(logrus.Fields{
				"slot": st.Slot(),
			}).Info("Saving hot state to DB")
		} else {
			if err := s.beaconDB.SaveState(ctx, st, blockRoot); err != nil {
				s.saveHotStateDB.lock.Unlock()
				return err
			}
			s.saveHotStateDB.blockRootsOfSavedStates = append(s.saveHotStateDB.blockRootsOfSavedStates, blockRoot)

			log.WithFields(logrus.Fields{
				"slot":                   st.Slot(),
				"totalHotStateSavedInDB": len(s.saveHotStateDB.blockRootsOfSavedStates),
			}).Info("Saving hot state to DB")
		}
	}
	s.saveHotStateDB.lock.Unlock()

	// Independent of saveHotStateDB: checkSaveHotStateDB flips that mode off on every block while finality
	// is healthy, so an archive node cannot rely on it for its restart-resume snapshots.
	if s.ArchivePending() {
		if err := s.saveArchiveResumeSnapshot(ctx, blockRoot, st); err != nil {
			return err
		}
	}

	// If the hot state is already in cache, one can be sure the state was processed and in the DB.
	if s.hotStateCache.has(blockRoot) {
		return nil
	}

	// Only on an epoch boundary slot, save epoch boundary state in epoch boundary root state cache.
	if slots.IsEpochStart(st.Slot()) {
		if err := s.epochBoundaryStateCache.put(blockRoot, st); err != nil {
			return err
		}
	} else {
		// Always check that the correct epoch boundary states have been saved
		// for the current epoch.
		epochStart, err := slots.EpochStart(slots.ToEpoch(st.Slot()))
		if err != nil {
			return err
		}
		bRoot, err := helpers.BlockRootAtSlot(st, epochStart)
		if err != nil {
			return err
		}
		_, ok, err := s.epochBoundaryStateCache.getByBlockRoot([32]byte(bRoot))
		if err != nil {
			return err
		}

		// We would only recover the boundary states under this condition:
		//
		// 1) Would indicate that the epoch boundary was skipped due to a missed slot, we
		// then recover by saving the state at that particular slot here.
		if !ok {
			// Only recover the state if it is in our hot state cache, otherwise we
			// simply skip this step.
			if s.hotStateCache.has([32]byte(bRoot)) {
				log.WithFields(logrus.Fields{
					"slot": epochStart,
					"root": bytesutil.ShortRoot(bRoot),
				}).Debug("Recovering state for epoch boundary cache")

				hState := s.hotStateCache.get([32]byte(bRoot))
				if err := s.epochBoundaryStateCache.put([32]byte(bRoot), hState); err != nil {
					return err
				}
			}
		}
	}

	if err := s.beaconDB.SaveStateSummary(ctx, &ethpb.StateSummary{
		Slot: st.Slot(),
		Root: blockRoot[:],
	}); err != nil {
		return err
	}

	// Store the copied state in the hot state cache.
	s.hotStateCache.put(blockRoot, st)

	return nil
}

// EnableSaveHotStateToDB enters the mode that saves hot beacon state to the DB.
// This usually gets triggered when there's long duration since finality.
func (s *State) EnableSaveHotStateToDB(_ context.Context) {
	s.saveHotStateDB.lock.Lock()
	defer s.saveHotStateDB.lock.Unlock()
	if s.saveHotStateDB.enabled {
		return
	}

	s.saveHotStateDB.enabled = true

	log.WithFields(logrus.Fields{
		"enabled":       s.saveHotStateDB.enabled,
		"slotsInterval": s.saveHotStateDB.duration,
	}).Warn("Entering mode to save hot states in DB")
}

// DisableSaveHotStateToDB exits the mode that saves beacon state to DB for the hot states.
// This usually gets triggered once there's finality after long duration since finality.
func (s *State) DisableSaveHotStateToDB(ctx context.Context) error {
	s.saveHotStateDB.lock.Lock()
	defer s.saveHotStateDB.lock.Unlock()
	if !s.saveHotStateDB.enabled {
		return nil
	}

	s.saveHotStateDB.enabled = false

	// Clearing the bucket would also drop the checkpoint origin state and the archive resume snapshots,
	// which backfill and the next boot depend on while regeneration is still running.
	if s.ArchivePending() {
		log.Warn("Exiting mode to save hot states in DB; keeping snapshots while archive regeneration runs")
		s.saveHotStateDB.blockRootsOfSavedStates = nil
		return nil
	}

	// Delete previous saved states in DB as we are turning this mode off.
	if features.Get().EnableStateDiff {
		log.WithFields(logrus.Fields{
			"enabled": s.saveHotStateDB.enabled,
		}).Warn("Exiting mode to save hot states in DB")

		clearer, ok := s.beaconDB.(hotStateSnapshotClearer)
		if !ok {
			return fmt.Errorf("hot state snapshot clearer not supported")
		}
		if err := clearer.ClearHotStateSnapshots(ctx); err != nil {
			return err
		}
	} else {
		log.WithFields(logrus.Fields{
			"enabled":          s.saveHotStateDB.enabled,
			"deletedHotStates": len(s.saveHotStateDB.blockRootsOfSavedStates),
		}).Warn("Exiting mode to save hot states in DB")

		if err := s.beaconDB.DeleteStates(ctx, s.saveHotStateDB.blockRootsOfSavedStates); err != nil {
			return err
		}
	}
	s.saveHotStateDB.blockRootsOfSavedStates = nil

	return nil
}

type hotStateSnapshotSaver interface {
	SaveHotStateSnapshot(ctx context.Context, st state.ReadOnlyBeaconState, root [32]byte) error
}

type hotStateSnapshotClearer interface {
	ClearHotStateSnapshots(ctx context.Context) error
}
