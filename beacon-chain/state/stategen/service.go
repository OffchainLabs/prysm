// Package stategen defines functions to regenerate beacon chain states
// by replaying blocks from a stored state checkpoint, useful for
// optimization and reducing a beacon node's resource consumption.
package stategen

import (
	"context"
	stderrors "errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/sync/backfill/coverage"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
)

const pubkeyCacheBatchSize = 1024 // Number of public keys a prefill worker validates at a time.

var (
	defaultHotStateDBInterval     primitives.Slot = 128  // Slots between two hot states saved to the DB without finality.
	archiveResumeSnapshotInterval primitives.Slot = 2048 // Slots between two full states saved by root during archive regeneration.
	populatePubkeyCacheOnce       sync.Once              // Ensures the public key cache is filled at most once per process.
)

// NilCheckableReadOnlyBalances adds the IsNil method to ReadOnlyBalances
// to allow checking if the underlying state value is nil.
type NilCheckableReadOnlyBalances interface {
	state.ReadOnlyBalances
	IsNil() bool
}

// StateManager represents a management object that handles the internal
// logic of maintaining both hot and cold states in DB.
type StateManager interface {
	Resume(ctx context.Context, fState state.BeaconState) (state.BeaconState, error)
	DisableSaveHotStateToDB(ctx context.Context) error
	EnableSaveHotStateToDB(_ context.Context)
	HasState(ctx context.Context, blockRoot [32]byte) (bool, error)
	DeleteStateFromCaches(ctx context.Context, blockRoot [32]byte) error
	ForceCheckpoint(ctx context.Context, root []byte) error
	SaveState(ctx context.Context, blockRoot [32]byte, st state.BeaconState) error
	SaveFinalizedState(fRoot [32]byte, fState state.BeaconState)
	MigrateToCold(ctx context.Context, fRoot [32]byte) error
	StateByRoot(ctx context.Context, blockRoot [32]byte) (state.BeaconState, error)
	StateByRootNoCopy(ctx context.Context, blockRoot [32]byte) (state.ReadOnlyBeaconState, error)
	ActiveNonSlashedBalancesByRoot(context.Context, [32]byte) ([]uint64, error)
	StateByRootIfCachedNoCopy(blockRoot [32]byte) state.ReadOnlyBeaconState
	StateByRootInitialSync(ctx context.Context, blockRoot [32]byte) (state.BeaconState, error)
	FinalizedReadOnlyBalances() NilCheckableReadOnlyBalances
}

// State is a concrete implementation of StateManager.
type State struct {
	beaconDB                db.NoHeadAccessDatabase
	slotsPerArchivedPoint   primitives.Slot
	hotStateCache           *hotStateCache
	finalizedInfo           *finalizedInfo
	epochBoundaryStateCache *epochBoundaryState
	saveHotStateDB          *saveHotStateDbConfig
	avb                     coverage.AvailableBlocker
	migrationLock           *sync.Mutex
	migratedSlot            primitives.Slot // guarded by migrationLock after initialization
	fc                      forkchoice.ForkChoicer
	archive                 *archiveState
}

// archiveState tracks whether an archive node is still regenerating history.
type archiveState struct {
	lock    sync.RWMutex
	pending bool
}

// This tracks the config in the event of long non-finality,
// how often does the node save hot states to db? what are
// the saved hot states in db?... etc
type saveHotStateDbConfig struct {
	enabled                 bool
	lock                    sync.Mutex
	duration                primitives.Slot
	blockRootsOfSavedStates [][32]byte
}

// finalizedInfo caches a finalized block root and its matching state for replay and balance lookups.
type finalizedInfo struct {
	root  [32]byte
	state state.BeaconState
	lock  sync.RWMutex
}

// Option is a functional option for controlling the initialization of a *State value
type Option func(*State)

// WithAvailableBlocker gives stategen an AvailableBlocker, which is used to determine if a given
// block is available. This is necessary because backfill creates a hole in the block history.
func WithAvailableBlocker(avb coverage.AvailableBlocker) Option {
	return func(sg *State) {
		sg.avb = avb
	}
}

// New returns a new state management object.
func New(beaconDB db.NoHeadAccessDatabase, fc forkchoice.ForkChoicer, opts ...Option) *State {
	s := &State{
		beaconDB:                beaconDB,
		hotStateCache:           newHotStateCache(),
		finalizedInfo:           &finalizedInfo{root: params.BeaconConfig().ZeroHash},
		slotsPerArchivedPoint:   params.BeaconConfig().SlotsPerArchivedPoint,
		epochBoundaryStateCache: newBoundaryStateCache(),
		saveHotStateDB: &saveHotStateDbConfig{
			duration: defaultHotStateDBInterval,
		},
		migrationLock: new(sync.Mutex),
		fc:            fc,
		archive:       &archiveState{},
	}
	for _, o := range opts {
		o(s)
	}
	fc.Lock()
	defer fc.Unlock()
	fc.SetBalancesByRooter(s.ActiveNonSlashedBalancesByRoot)
	fc.SetVoterBalancesByRooter(s.VoterBalancesByRoot)
	return s
}

// Resume resumes a new state management object from previously saved finalized checkpoint in DB.
func (s *State) Resume(ctx context.Context, fState state.BeaconState) (state.BeaconState, error) {
	ctx, span := trace.StartSpan(ctx, "stateGen.Resume")
	defer span.End()

	c, err := s.beaconDB.FinalizedCheckpoint(ctx)
	if err != nil {
		return nil, err
	}
	fRoot := bytesutil.ToBytes32(c.Root)
	st := fState
	// Resume as genesis state if last finalized root is zero hashes.
	if fRoot == params.BeaconConfig().ZeroHash {
		st, err = s.beaconDB.GenesisState(ctx)
		if err != nil {
			return nil, errors.Wrap(err, "could not get genesis state")
		}
		// Save genesis state in the hot state cache.
		gbr, err := s.beaconDB.GenesisBlockRoot(ctx)
		if err != nil {
			return nil, stderrors.Join(ErrNoGenesisBlock, err)
		}
		fRoot = gbr
		if err := s.SaveState(ctx, gbr, st); err != nil {
			return nil, errors.Wrap(err, "could not save genesis state")
		}
	}

	if st == nil || st.IsNil() {
		return nil, errors.New("finalized state is nil")
	}

	go func() {
		if err := s.beaconDB.CleanUpDirtyStates(ctx, s.slotsPerArchivedPoint); err != nil {
			log.WithError(err).Error("Could not clean up dirty states")
		}
	}()

	s.migratedSlot = st.Slot()
	migrateToColdMigratedSlot.Set(float64(s.migratedSlot))
	s.finalizedInfo = &finalizedInfo{root: fRoot, state: st.Copy()}

	// Fill the cache in the background. A failure is not fatal, because missing keys are validated on demand.
	go func() {
		if err := populatePubkeyCache(ctx, st); err != nil {
			log.WithError(err).Error("Could not populate pubkey cache")
		}
	}()

	return st, nil
}

// populatePubkeyCache fills the BLS public key cache with the active validators of the state.
// It blocks until the cache is filled. Only the first call of the process does the work, the next ones return nil.
func populatePubkeyCache(ctx context.Context, st state.ReadOnlyBeaconState) error {
	// XMSS keys need no decompression, so there is nothing to cache.
	if st.Version() == version.PQ {
		return nil
	}

	var err error
	populatePubkeyCacheOnce.Do(func() {
		workers := runtime.GOMAXPROCS(0)
		log.WithField("workers", workers).Debug("Populating pubkey cache")

		start := time.Now()
		if err = fillPubkeyCache(ctx, st, slots.ToEpoch(st.Slot()), workers); err != nil {
			err = fmt.Errorf("fill pubkey cache: %w", err)
			return
		}

		log.WithFields(logrus.Fields{
			"duration": time.Since(start),
			"workers":  workers,
		}).Debug("Done populating pubkey cache")
	})

	return err
}

// fillPubkeyCache decompresses, validates and caches the public keys of all validators active at the epoch.
// It stops at the first invalid key, or when the context is done.
func fillPubkeyCache(ctx context.Context, st state.ReadOnlyBeaconState, epoch primitives.Epoch, workers int) error {
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(workers)

	// submit blocks while all workers are busy, which bounds the number of batches in memory.
	submit := func(batch [][fieldparams.BLSPubkeyLength]byte) {
		g.Go(func() error {
			for i := range batch {
				if err := gctx.Err(); err != nil {
					return fmt.Errorf("context done: %w", err)
				}

				if _, err := bls.PublicKeyFromBytes(batch[i][:]); err != nil {
					return fmt.Errorf("public key from bytes %#x: %w", batch[i], err)
				}
			}

			return nil
		})
	}

	batch := make([][fieldparams.BLSPubkeyLength]byte, 0, pubkeyCacheBatchSize)
	for _, val := range st.ValidatorsReadOnlySeq() {
		if gctx.Err() != nil {
			break
		}

		// Do not cache for non-active validators.
		if !helpers.IsActiveValidatorUsingTrie(val, epoch) {
			continue
		}

		batch = append(batch, val.PublicKey())
		if len(batch) == pubkeyCacheBatchSize {
			submit(batch)
			batch = make([][fieldparams.BLSPubkeyLength]byte, 0, pubkeyCacheBatchSize)
		}
	}

	submit(batch)

	if err := g.Wait(); err != nil {
		return fmt.Errorf("wait for workers: %w", err)
	}

	// The loop can stop early without any worker noticing the cancellation.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("context done: %w", err)
	}

	return nil
}

// SaveFinalizedState caches a finalized block root and its matching state.
func (s *State) SaveFinalizedState(fRoot [32]byte, fState state.BeaconState) {
	s.finalizedInfo.lock.Lock()
	defer s.finalizedInfo.lock.Unlock()
	s.finalizedInfo.root = fRoot
	s.finalizedInfo.state = fState.Copy()
}

// finalizedStateIfRoot returns a copy of the cached finalized state only if
// the cached finalized root matches r at the moment of the read.
func (s *State) finalizedStateIfRoot(r [32]byte) state.BeaconState {
	s.finalizedInfo.lock.RLock()
	defer s.finalizedInfo.lock.RUnlock()
	if r != s.finalizedInfo.root || s.finalizedInfo.state == nil {
		return nil
	}
	return s.finalizedInfo.state.Copy()
}

// Returns the finalized state as a ReadOnlyBalances so that it can be used read-only without copying.
func (s *State) FinalizedReadOnlyBalances() NilCheckableReadOnlyBalances {
	return s.finalizedInfo.state
}
