// Package initialsync includes all initial block download and processing
// logic for the beacon node, using a round robin strategy and a finite-state-machine
// to handle edge-cases in a beacon node's sync status.
package initialsync

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	blockfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/block"
	statefeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/das"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/filesystem"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptypes "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/sync"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/container/slice"
	"github.com/OffchainLabs/prysm/v7/crypto/rand"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	prysmTime "github.com/OffchainLabs/prysm/v7/time"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/paulbellamy/ratecounter"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

var (
	_ runtime.Service = (*Service)(nil)

	noRequiredPeersWait = 30 * time.Second // How long a node behind its peers waits for a peer to sync from, with 0 required peers.
)

// blockchainService defines the interface for interaction with block chain service.
type blockchainService interface {
	blockchain.BlockReceiver
	blockchain.ExecutionPayloadEnvelopeReceiver
	blockchain.ChainInfoFetcher
}

// Config to set up the initial sync service.
type Config struct {
	P2P                 p2p.P2P
	DB                  db.NoHeadAccessDatabase
	Chain               blockchainService
	StateNotifier       statefeed.Notifier
	BlockNotifier       blockfeed.Notifier
	ClockWaiter         startup.ClockWaiter
	SyncNeedsWaiter     func() (das.SyncNeeds, error)
	InitialSyncComplete chan struct{}
	BlobStorage         *filesystem.BlobStorage
	DataColumnStorage   *filesystem.DataColumnStorage
}

// Service service.
type Service struct {
	cfg                    *Config
	ctx                    context.Context
	cancel                 context.CancelFunc
	synced                 *atomic.Bool
	chainStarted           *atomic.Bool
	counter                *ratecounter.RateCounter
	genesisChan            chan time.Time
	clock                  *startup.Clock
	verifierWaiter         *verification.InitializerWaiter
	newBlobVerifier        verification.NewBlobVerifier
	newDataColumnsVerifier verification.NewDataColumnsVerifier
	ctxMap                 sync.ContextByteVersions
	genesisTime            time.Time
	blobRetentionChecker   das.RetentionChecker
}

// Option is a functional option for the initial-sync Service.
type Option func(*Service)

// WithVerifierWaiter sets the verification.InitializerWaiter
// for the initial-sync Service.
func WithVerifierWaiter(viw *verification.InitializerWaiter) Option {
	return func(s *Service) {
		s.verifierWaiter = viw
	}
}

// WithSyncChecker registers the initial sync service
// in the checker.
func WithSyncChecker(checker *SyncChecker) Option {
	return func(service *Service) {
		checker.Svc = service
	}
}

// SyncChecker allows other services to check the current status of
// initial-sync and use that internally in their service.
type SyncChecker struct {
	Svc *Service
}

// Synced returns the status of the service.
func (s *SyncChecker) Synced() bool {
	if s.Svc == nil {
		log.Warn("Calling sync checker with a nil service initialized")
		return false
	}
	return s.Svc.Synced()
}

// NewService configures the initial sync service responsible for bringing the node up to the
// latest head of the blockchain.
func NewService(ctx context.Context, cfg *Config, opts ...Option) *Service {
	ctx, cancel := context.WithCancel(ctx)
	s := &Service{
		cfg:          cfg,
		ctx:          ctx,
		cancel:       cancel,
		synced:       &atomic.Bool{},
		chainStarted: &atomic.Bool{},
		counter:      ratecounter.NewRateCounter(counterSeconds * time.Second),
		genesisChan:  make(chan time.Time),
		clock:        startup.NewClock(time.Unix(0, 0), [32]byte{}), // default clock to prevent panic
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Start the initial sync service.
func (s *Service) Start() {
	log.Info("Waiting for state to be initialized")
	clock, err := s.cfg.ClockWaiter.WaitForClock(s.ctx)
	if err != nil {
		log.WithError(err).Error("Initial-sync failed to receive startup event")
		return
	}
	s.clock = clock

	if s.blobRetentionChecker == nil {
		if s.cfg.SyncNeedsWaiter == nil {
			log.Error("Initial-sync service missing sync needs waiter; cannot start")
			return
		}
		syncNeeds, err := s.cfg.SyncNeedsWaiter()
		if err != nil {
			log.WithError(err).Error("Initial-sync failed to receive sync needs")
			return
		}
		s.blobRetentionChecker = syncNeeds.BlobRetentionChecker()
	}

	log.Info("Received state initialized event")
	ctxMap, err := sync.ContextByteVersionsForValRoot(clock.GenesisValidatorsRoot())
	if err != nil {
		log.WithField("genesisValidatorRoot", clock.GenesisValidatorsRoot()).
			WithError(err).Error("Unable to initialize context version map using genesis validator")
		return
	}
	s.ctxMap = ctxMap

	v, err := s.verifierWaiter.WaitForInitializer(s.ctx)
	if err != nil {
		log.WithError(err).Error("Could not get verification initializer")
		return
	}
	s.newBlobVerifier = newBlobVerifierFromInitializer(v)
	s.newDataColumnsVerifier = newDataColumnsVerifierFromInitializer(v)

	gt := clock.GenesisTime()
	if gt.IsZero() {
		log.Debug("Exiting Initial Sync Service")
		return
	}
	s.genesisTime = gt
	if s.genesisTime.After(prysmTime.Now()) {
		s.markSynced()
		log.WithField("genesisTime", s.genesisTime).Info("Genesis time has not arrived - not syncing")
		return
	}
	currentSlot := clock.CurrentSlot()
	if slots.ToEpoch(currentSlot) == 0 {
		log.WithField("genesisTime", s.genesisTime).Info("Chain started within the last epoch - not syncing")
		s.markSynced()
		return
	}
	s.chainStarted.Store(true)
	log.Info("Starting initial chain sync...")

	// Initial sync completion must be slot-precise. Being in the same epoch can still
	// leave the node several slots behind the current head.
	if s.cfg.Chain.HeadSlot() >= currentSlot {
		log.Info("Already synced to the current chain head")
		s.markSynced()
		return
	}

	// With 0 required peers, sync from the peers available shortly, or enter regular sync without them.
	if flags.Get().MinimumSyncPeers == 0 {
		found, err := s.waitForSuitablePeer(noRequiredPeersWait)
		if err != nil {
			log.WithError(err).Error("Error waiting for a suitable peer")
			return
		}

		if !found {
			log.Info("No peer to sync from and number of peers required for sync set at 0, entering regular sync")
			s.markSynced()
			return
		}
	}

	peers, err := s.waitForMinimumPeers()
	if err != nil {
		log.WithError(err).Error("Error waiting for minimum number of peers")
		return
	}

	if err := s.fetchOriginSidecars(peers); err != nil {
		log.WithError(err).Error("Error fetching origin sidecars")
		return
	}
	if err := s.roundRobinSync(); err != nil {
		if errors.Is(s.ctx.Err(), context.Canceled) {
			return
		}
		panic(err) // lint:nopanic -- Unexpected error. This should probably be surfaced with a returned error.
	}
	log.WithField("slot", s.cfg.Chain.HeadSlot()).Info("Synced up to")
	s.markSynced()
}

// fetchOriginSidecars fetches origin sidecars
func (s *Service) fetchOriginSidecars(peers []peer.ID) error {
	blockRoot, err := s.cfg.DB.OriginCheckpointBlockRoot(s.ctx)
	if errors.Is(err, db.ErrNotFoundOriginBlockRoot) {
		return nil
	}

	if err != nil {
		return errors.Wrap(err, "error fetching origin checkpoint blockroot")
	}

	block, err := s.cfg.DB.Block(s.ctx, blockRoot)
	if err != nil {
		return errors.Wrap(err, "block")
	}
	if block == nil || block.IsNil() {
		return errors.Errorf("origin block for root %#x not found in database", blockRoot)
	}

	currentSlot, blockSlot := s.clock.CurrentSlot(), block.Block().Slot()
	currentEpoch, blockEpoch := slots.ToEpoch(currentSlot), slots.ToEpoch(blockSlot)

	if !params.WithinDAPeriod(blockEpoch, currentEpoch) {
		return nil
	}

	roBlock, err := blocks.NewROBlockWithRoot(block, blockRoot)
	if err != nil {
		return errors.Wrap(err, "new ro block with root")
	}

	blockVersion := roBlock.Version()

	// Gloas DA is on the payload envelope; forward sync imports it if the origin's payload was revealed.
	if blockVersion >= version.Gloas {
		return nil
	}

	if blockVersion >= version.Fulu {
		if err := s.fetchOriginDataColumnSidecars(roBlock); err != nil {
			return errors.Wrap(err, "fetch origin columns")
		}
		return nil
	}

	if blockVersion >= version.Deneb {
		if err := s.fetchOriginBlobSidecars(peers, roBlock); err != nil {
			return errors.Wrap(err, "fetch origin blobs")
		}
	}

	return nil
}

// Stop initial sync.
func (s *Service) Stop() error {
	s.cancel()
	return nil
}

// Status of initial sync.
func (s *Service) Status() error {
	if !s.synced.Load() && s.chainStarted.Load() {
		return errors.New("syncing")
	}
	return nil
}

// Syncing returns true if initial sync is still running.
func (s *Service) Syncing() bool {
	return !s.synced.Load()
}

// Initialized returns true if initial sync has been started.
func (s *Service) Initialized() bool {
	return s.chainStarted.Load()
}

// Synced returns true if initial sync has been completed.
func (s *Service) Synced() bool {
	return s.synced.Load()
}

// Resync allows a node to start syncing again if it has fallen
// behind the current network head.
func (s *Service) Resync() error {
	headState, err := s.cfg.Chain.HeadState(s.ctx)
	if err != nil || headState == nil || headState.IsNil() {
		return errors.Errorf("could not retrieve head state: %v", err)
	}

	// Set it to false since we are syncing again.
	s.synced.Store(false)
	defer func() { s.synced.Store(true) }() // Reset it at the end of the method.

	_, err = s.waitForMinimumPeers()
	if err != nil {
		return err
	}
	l := log
	if err = s.roundRobinSync(); err != nil {
		l = log.WithError(err)
	}
	l.WithField("slot", s.cfg.Chain.HeadSlot()).Info("Resync attempt complete")
	return nil
}

func (s *Service) waitForMinimumPeers() ([]peer.ID, error) {
	required := min(flags.Get().MinimumSyncPeers, params.BeaconConfig().MaxPeersToSync)
	for {
		if s.ctx.Err() != nil {
			return nil, s.ctx.Err()
		}
		cp := s.cfg.Chain.FinalizedCheckpt()
		_, peers := s.cfg.P2P.Peers().BestNonFinalized(flags.Get().MinimumSyncPeers, cp.Epoch)
		if len(peers) >= required {
			return peers, nil
		}
		log.WithFields(logrus.Fields{
			"suitable": len(peers),
			"required": required,
		}).Info("Waiting for enough suitable peers before syncing")
		select {
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		case <-time.After(handshakePollingInterval):
		}
	}
}

// waitForSuitablePeer waits up to `timeout` for a peer suitable to sync from, and reports whether one is connected.
// It returns an error if the service stops first.
func (s *Service) waitForSuitablePeer(timeout time.Duration) (bool, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	for {
		cp := s.cfg.Chain.FinalizedCheckpt()
		if _, peers := s.cfg.P2P.Peers().BestNonFinalized(1, cp.Epoch); len(peers) > 0 {
			return true, nil
		}

		select {
		case <-s.ctx.Done():
			return false, fmt.Errorf("wait for a suitable peer: %w", s.ctx.Err())
		case <-deadline.C:
			return false, nil
		case <-time.After(handshakePollingInterval):
		}
	}
}

// markSynced marks node as synced and notifies feed listeners.
func (s *Service) markSynced() {
	s.synced.Store(true)
	close(s.cfg.InitialSyncComplete)
}

func missingBlobRequest(blk blocks.ROBlock, store *filesystem.BlobStorage) (p2ptypes.BlobSidecarsByRootReq, error) {
	r := blk.Root()
	if blk.Version() < version.Deneb {
		return nil, nil
	}
	cmts, err := blk.Block().Body().BlobKzgCommitments()
	if err != nil {
		log.WithField("root", r).Error("Error reading commitments from checkpoint sync origin block")
		return nil, err
	}
	if len(cmts) == 0 {
		return nil, nil
	}
	onDisk := store.Summary(r)
	req := make(p2ptypes.BlobSidecarsByRootReq, 0, len(cmts))
	for i := range cmts {
		if onDisk.HasIndex(uint64(i)) {
			continue
		}
		req = append(req, &eth.BlobIdentifier{BlockRoot: r[:], Index: uint64(i)})
	}
	return req, nil
}

func (s *Service) fetchOriginBlobSidecars(pids []peer.ID, rob blocks.ROBlock) error {
	r := rob.Root()

	req, err := missingBlobRequest(rob, s.cfg.BlobStorage)
	if err != nil {
		return err
	}
	if len(req) == 0 {
		log.WithField("root", fmt.Sprintf("%#x", r)).Debug("All blobs for checkpoint block are present")
		return nil
	}
	shufflePeers(pids)
	for i := range pids {
		blobSidecars, err := sync.SendBlobSidecarByRoot(s.ctx, s.clock, s.cfg.P2P, pids[i], s.ctxMap, &req, rob.Block().Slot())
		if err != nil {
			continue
		}

		if len(blobSidecars) != len(req) {
			continue
		}
		bv := verification.NewBlobBatchVerifier(s.newBlobVerifier, verification.InitsyncBlobSidecarRequirements)
		avs := das.NewLazilyPersistentStore(s.cfg.BlobStorage, bv, s.blobRetentionChecker)
		current := s.clock.CurrentSlot()
		if err := avs.Persist(current, blobSidecars...); err != nil {
			return err
		}

		if err := avs.IsDataAvailable(s.ctx, current, rob); err != nil {
			log.WithField("root", fmt.Sprintf("%#x", r)).WithField("peerID", pids[i]).Warn("Blobs from peer for origin block were unusable")
			continue
		}
		log.WithField("nBlobs", len(blobSidecars)).WithField("root", fmt.Sprintf("%#x", r)).Info("Successfully downloaded blobs for checkpoint sync block")
		return nil
	}
	return fmt.Errorf("no connected peer able to provide blobs for checkpoint sync block %#x", r)
}

func (s *Service) fetchOriginDataColumnSidecars(roBlock blocks.ROBlock) error {
	const (
		errorMessage     = "Failed to fetch origin data column sidecars"
		warningIteration = 10
	)

	samplesPerSlot := params.BeaconConfig().SamplesPerSlot

	// Return early if the origin block has no blob commitments.
	commitments, err := roBlock.Block().Body().BlobKzgCommitments()
	if err != nil {
		return errors.Wrap(err, "fetch blob commitments")
	}

	if len(commitments) == 0 {
		return nil
	}

	// Compute the indices we need to custody.
	custodyGroupCount, err := s.cfg.P2P.CustodyGroupCount(s.ctx)
	if err != nil {
		return errors.Wrap(err, "custody group count")
	}

	samplingSize := max(custodyGroupCount, samplesPerSlot)
	info, _, err := peerdas.Info(s.cfg.P2P.NodeID(), samplingSize)
	if err != nil {
		return errors.Wrap(err, "fetch peer info")
	}

	root := roBlock.Root()

	log := log.WithFields(logrus.Fields{
		"blockRoot":       fmt.Sprintf("%#x", roBlock.Root()),
		"blobCount":       len(commitments),
		"dataColumnCount": len(info.CustodyColumns),
	})

	// Check if some needed data column sidecars are missing.
	stored := s.cfg.DataColumnStorage.Summary(root).Stored()
	missing := make(map[uint64]bool, len(info.CustodyColumns))
	for column := range info.CustodyColumns {
		if !stored[column] {
			missing[column] = true
		}
	}

	if len(missing) == 0 {
		// All needed data column sidecars are present, exit early.
		log.Info("All needed origin data column sidecars are already present")

		return nil
	}

	params := sync.DataColumnSidecarsParams{
		Ctx:                     s.ctx,
		Tor:                     s.clock,
		P2P:                     s.cfg.P2P,
		CtxMap:                  s.ctxMap,
		Storage:                 s.cfg.DataColumnStorage,
		NewVerifier:             s.newDataColumnsVerifier,
		DownscorePeerOnRPCFault: true,
	}

	for attempt := uint64(0); ; attempt++ {
		// Retrieve missing data column sidecars.
		verifiedRoSidecarsByRoot, missingIndicesByRoot, err := sync.FetchDataColumnSidecars(params, []blocks.ROBlock{roBlock}, missing)
		if err != nil {
			return errors.Wrap(err, "fetch data column sidecars")
		}

		// Save retrieved data column sidecars.
		if err := s.cfg.DataColumnStorage.Save(verifiedRoSidecarsByRoot[root]); err != nil {
			return errors.Wrap(err, "save data column sidecars")
		}

		// Check if some needed data column sidecars are missing.
		if len(missingIndicesByRoot) == 0 {
			log.Info("Retrieved all needed origin data column sidecars")

			return nil
		}

		// Some sidecars are still missing.
		log := log.WithFields(logrus.Fields{
			"attempt":        attempt,
			"missingIndices": slice.SortedPrettySliceFromMap(missingIndicesByRoot[root]),
		})

		logFunc := log.Debug
		if attempt > 0 && attempt%warningIteration == 0 {
			logFunc = log.Warning
		}

		logFunc("Failed to fetch some origin data column sidecars, retrying later")
	}
}

func shufflePeers(pids []peer.ID) {
	rg := rand.NewGenerator()
	rg.Shuffle(len(pids), func(i, j int) {
		pids[i], pids[j] = pids[j], pids[i]
	})
}

func newBlobVerifierFromInitializer(ini *verification.Initializer) verification.NewBlobVerifier {
	return func(b blocks.ROBlob, reqs []verification.Requirement) verification.BlobVerifier {
		return ini.NewBlobVerifier(b, reqs)
	}
}

func newDataColumnsVerifierFromInitializer(ini *verification.Initializer) verification.NewDataColumnsVerifier {
	return func(roDataColumns []blocks.RODataColumn, reqs []verification.Requirement) verification.DataColumnsVerifier {
		return ini.NewDataColumnsVerifier(roDataColumns, reqs)
	}
}
