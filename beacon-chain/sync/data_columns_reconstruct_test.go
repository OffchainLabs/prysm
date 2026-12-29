package sync

import (
	"context"
	"math/rand"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/kzg"
	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/filesystem"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

func TestProcessDataColumnSidecarsFromReconstruction(t *testing.T) {
	const blobCount = 4

	ctx := t.Context()

	// Start the trusted setup.
	err := kzg.Start()
	require.NoError(t, err)

	roBlock, _, verifiedRoDataColumns := util.GenerateTestFuluBlockWithSidecars(t, blobCount)
	require.Equal(t, fieldparams.NumberOfColumns, len(verifiedRoDataColumns))

	minimumCount := peerdas.MinimumColumnCountToReconstruct()

	t.Run("not enough stored sidecars", func(t *testing.T) {
		storage := filesystem.NewEphemeralDataColumnStorage(t)
		err := storage.Save(verifiedRoDataColumns[:minimumCount-1])
		require.NoError(t, err)

		service := NewService(ctx, WithP2P(p2ptest.NewTestP2P(t)), WithDataColumnStorage(storage))
		err = service.processDataColumnSidecarsFromReconstruction(ctx, verifiedRoDataColumns[0])
		require.NoError(t, err)
	})

	t.Run("all stored sidecars", func(t *testing.T) {
		storage := filesystem.NewEphemeralDataColumnStorage(t)
		err := storage.Save(verifiedRoDataColumns)
		require.NoError(t, err)

		service := NewService(ctx, WithP2P(p2ptest.NewTestP2P(t)), WithDataColumnStorage(storage))
		err = service.processDataColumnSidecarsFromReconstruction(ctx, verifiedRoDataColumns[0])
		require.NoError(t, err)
	})

	t.Run("should reconstruct", func(t *testing.T) {
		chainService := &mockChain.ChainService{}
		p2p := newSupernodeP2P(t)
		// Enable the partial column broadcaster.
		p2p.EnablePartialColumnBroadcaster()
		storage := filesystem.NewEphemeralDataColumnStorage(t)

		service := NewService(
			ctx,
			WithP2P(p2p),
			WithDataColumnStorage(storage),
			WithChainService(chainService),
			WithOperationNotifier(chainService.OperationNotifier()),
		)

		minimumCount := peerdas.MinimumColumnCountToReconstruct()
		receivedBeforeReconstruction := verifiedRoDataColumns[:minimumCount]

		err = service.receiveDataColumnSidecars(ctx, receivedBeforeReconstruction)
		require.NoError(t, err)

		err = storage.Save(receivedBeforeReconstruction)
		require.NoError(t, err)

		require.Equal(t, false, p2p.BroadcastCalled.Load())

		// Check received indices before reconstruction.
		require.Equal(t, minimumCount, uint64(len(chainService.DataColumns)))
		for i, actual := range chainService.DataColumns {
			require.Equal(t, uint64(i), actual.Index())
		}

		// Run the reconstruction.
		err = service.processDataColumnSidecarsFromReconstruction(ctx, verifiedRoDataColumns[0])
		require.NoError(t, err)

		block := roBlock.Block()
		slot := block.Slot()
		proposerIndex := block.ProposerIndex()

		// A supernode needs all the columns.
		require.Equal(t, fieldparams.NumberOfColumns, len(chainService.DataColumns))
		for _, actual := range chainService.DataColumns {
			require.Equal(t, true, service.hasSeenDataColumnIndex(slot, proposerIndex, actual.Index()))
		}

		require.Equal(t, true, p2p.BroadcastCalled.Load())

		// Only the reconstructed columns are broadcast.
		broadcastedPartials := p2p.BroadcastedPartialColumns()
		require.Equal(t, fieldparams.NumberOfColumns-int(minimumCount), len(broadcastedPartials))
		for _, partial := range broadcastedPartials {
			require.Equal(t, true, partial.Index() >= minimumCount)
		}
	})
}

func TestProcessDataColumnSidecarsFromReconstruction_Gloas(t *testing.T) {
	const blobCount = 4

	ctx := t.Context()
	require.NoError(t, kzg.Start())

	// Build real cells and proofs with the Fulu generator, then re-wrap them as Gloas sidecars
	// committed to a Gloas block whose bid carries the commitments.
	_, _, fuluSidecars := util.GenerateTestFuluBlockWithSidecars(t, blobCount)
	require.Equal(t, fieldparams.NumberOfColumns, len(fuluSidecars))
	commitments, err := fuluSidecars[0].KzgCommitments()
	require.NoError(t, err)

	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	blockPb := util.NewBeaconBlockGloas()
	blockPb.Block.Slot = fuluSidecars[0].Slot()
	blockPb.Block.Body.SignedExecutionPayloadBid.Message.BlobKzgCommitments = commitments
	signedBlock, err := blocks.NewSignedBeaconBlock(blockPb)
	require.NoError(t, err)
	root, err := signedBlock.Block().HashTreeRoot()
	require.NoError(t, err)

	gloasSidecars := make([]blocks.VerifiedRODataColumn, 0, len(fuluSidecars))
	for _, sidecar := range fuluSidecars {
		ro, err := blocks.NewRODataColumnGloasWithRoot(&ethpb.DataColumnSidecarGloas{
			Index:           sidecar.Index(),
			Slot:            sidecar.Slot(),
			BeaconBlockRoot: root[:],
			Column:          sidecar.Column(),
			KzgProofs:       sidecar.KzgProofs(),
		}, root)
		require.NoError(t, err)
		gloasSidecars = append(gloasSidecars, blocks.NewVerifiedRODataColumn(ro))
	}

	minimumCount := peerdas.MinimumColumnCountToReconstruct()

	// newService wires a service with the partial broadcaster enabled and exactly enough columns
	// received and stored to allow reconstruction. The block is saved to the DB only on request.
	newService := func(t *testing.T, saveBlock bool) (*Service, *p2ptest.TestP2P, *mockChain.ChainService) {
		beaconDB := dbtest.SetupDB(t)
		if saveBlock {
			require.NoError(t, beaconDB.SaveBlock(ctx, signedBlock))
		}

		chainService := &mockChain.ChainService{}
		p2p := newSupernodeP2P(t)
		p2p.EnablePartialColumnBroadcaster()
		storage := filesystem.NewEphemeralDataColumnStorage(t)

		service := NewService(
			ctx,
			WithP2P(p2p),
			WithDatabase(beaconDB),
			WithDataColumnStorage(storage),
			WithChainService(chainService),
			WithOperationNotifier(chainService.OperationNotifier()),
		)

		received := gloasSidecars[:minimumCount]
		require.NoError(t, service.receiveDataColumnSidecars(ctx, received))
		require.NoError(t, storage.Save(received))
		require.Equal(t, minimumCount, uint64(len(chainService.DataColumns)))

		return service, p2p, chainService
	}

	t.Run("block in db seeds bid commitments and broadcasts partial columns", func(t *testing.T) {
		service, p2p, chainService := newService(t, true)

		require.NoError(t, service.processDataColumnSidecarsFromReconstruction(ctx, gloasSidecars[0]))

		require.Equal(t, true, p2p.BroadcastCalled.Load())
		partials := p2p.BroadcastedPartialColumns()
		require.NotEqual(t, 0, len(partials))
		for _, partial := range partials {
			require.Equal(t, true, partial.IsGloas())
			got, err := partial.KzgCommitments()
			require.NoError(t, err)
			require.DeepEqual(t, commitments, got)
			require.Equal(t, true, service.hasSeenDataColumnRootIndex(root, partial.Index()))
		}
		// One partial column per reconstructed column we needed, on top of the ones received up front.
		require.Equal(t, int(minimumCount)+len(partials), len(chainService.DataColumns))
	})

	t.Run("block missing from db skips partial columns but still broadcasts full columns", func(t *testing.T) {
		hook := logTest.NewGlobal()
		service, p2p, chainService := newService(t, false)

		require.NoError(t, service.processDataColumnSidecarsFromReconstruction(ctx, gloasSidecars[0]))

		require.LogsContain(t, hook, "Failed to get bid commitments for reconstructed Gloas columns")
		require.Equal(t, true, p2p.BroadcastCalled.Load())
		require.Equal(t, 0, len(p2p.BroadcastedPartialColumns()))
		require.Equal(t, true, len(chainService.DataColumns) > int(minimumCount))
	})
}

func TestRandomQuietPeriod(t *testing.T) {
	const (
		seed     = 42
		expected = 187302836 * time.Nanosecond // 150 ms + 0.373... * 100 ms
	)

	service := NewService(
		t.Context(),
		WithP2P(p2ptest.NewTestP2P(t)),
		WithReconstructionRandGen(rand.New(rand.NewSource(seed))),
	)

	require.Equal(t, expected, service.randomQuietPeriod())
}

func TestReconstructionDeadline(t *testing.T) {
	const slot = 10

	genesis := time.Unix(1_000_000, 0)
	slotStart := genesis.Add(slot * 12 * time.Second)
	service := &Service{cfg: &config{clock: startup.NewClock(genesis, [32]byte{})}}

	t.Run("before Gloas", func(t *testing.T) {
		deadline, err := service.reconstructionDeadline(slot, false)
		require.NoError(t, err)
		require.Equal(t, 2*time.Second, deadline.Sub(slotStart))
	})

	t.Run("Gloas", func(t *testing.T) {
		deadline, err := service.reconstructionDeadline(slot, true)
		require.NoError(t, err)
		require.Equal(t, 7*time.Second, deadline.Sub(slotStart))
	})

	t.Run("short slots", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.SecondsPerSlot = 6
		cfg.SlotDurationMilliseconds = 6000
		params.OverrideBeaconConfig(cfg)

		deadline, err := service.reconstructionDeadline(slot, false)
		require.NoError(t, err)
		require.Equal(t, time.Second, deadline.Sub(genesis.Add(slot*6*time.Second)))
	})
}

func TestWaitForQuietColumns(t *testing.T) {
	const (
		blobCount      = 1
		maxQuietPeriod = reconstructionQuietPeriod + reconstructionMaxJitter
	)

	require.NoError(t, kzg.Start())
	roBlock, _, sidecars := util.GenerateTestFuluBlockWithSidecars(t, blobCount)
	root := roBlock.Root()
	minimumCount := int(peerdas.MinimumColumnCountToReconstruct())

	// newStorage must be called outside of the synctest bubble, since the storage starts a long-lived goroutine.
	newStorage := func(t *testing.T) *filesystem.DataColumnStorage {
		storage := filesystem.NewEphemeralDataColumnStorage(t)
		require.NoError(t, storage.Save(sidecars[:minimumCount]))

		return storage
	}

	// newService must be called in the synctest bubble. The current time is `timeIntoSlot` after the start of the slot 0.
	newService := func(storage *filesystem.DataColumnStorage, timeIntoSlot time.Duration) *Service {
		return &Service{
			cfg: &config{
				clock:             startup.NewClock(time.Now().Add(-timeIntoSlot), [32]byte{}),
				dataColumnStorage: storage,
			},
			reconstructionRandGen: rand.New(rand.NewSource(42)),
		}
	}

	t.Run("no new column", func(t *testing.T) {
		storage := newStorage(t)
		synctest.Test(t, func(t *testing.T) {
			service := newService(storage, time.Second)

			start := time.Now()
			require.NoError(t, service.waitForQuietColumns(t.Context(), root, 0, false))

			elapsed := time.Since(start)
			require.Equal(t, true, elapsed >= reconstructionQuietPeriod && elapsed <= maxQuietPeriod)
		})
	})

	t.Run("new columns extend the wait", func(t *testing.T) {
		storage := newStorage(t)
		synctest.Test(t, func(t *testing.T) {
			const (
				newColumnCount = 5
				interval       = 100 * time.Millisecond
			)

			service := newService(storage, time.Second)

			start := time.Now()
			var wg sync.WaitGroup
			wg.Go(func() {
				for i := range newColumnCount {
					time.Sleep(interval)
					assert.NoError(t, storage.Save(sidecars[minimumCount+i:minimumCount+i+1]))
				}
			})

			require.NoError(t, service.waitForQuietColumns(t.Context(), root, 0, false))

			elapsed := time.Since(start)
			lastColumn := newColumnCount * interval
			require.Equal(t, true, elapsed >= lastColumn+reconstructionQuietPeriod && elapsed <= lastColumn+2*maxQuietPeriod)
			wg.Wait()
		})
	})

	// In these cases, new columns never stop arriving.
	deadlineCases := []struct {
		name         string
		timeIntoSlot time.Duration
		isGloas      bool
		minimum      time.Duration
		maximum      time.Duration
	}{
		{name: "new columns do not extend the wait after the deadline", timeIntoSlot: time.Second, minimum: time.Second, maximum: time.Second},
		{name: "new columns do not extend the wait after the deadline - Gloas", timeIntoSlot: 6 * time.Second, isGloas: true, minimum: time.Second, maximum: time.Second},
		{name: "one quiet period if the deadline has already passed", timeIntoSlot: 6 * time.Second, minimum: reconstructionQuietPeriod, maximum: maxQuietPeriod},
	}

	for _, tc := range deadlineCases {
		t.Run(tc.name, func(t *testing.T) {
			storage := newStorage(t)
			synctest.Test(t, func(t *testing.T) {
				const interval = 100 * time.Millisecond

				service := newService(storage, tc.timeIntoSlot)

				start := time.Now()
				var wg sync.WaitGroup
				wg.Go(func() {
					for i := range fieldparams.NumberOfColumns - minimumCount {
						time.Sleep(interval)
						assert.NoError(t, storage.Save(sidecars[minimumCount+i:minimumCount+i+1]))
					}
				})

				require.NoError(t, service.waitForQuietColumns(t.Context(), root, 0, tc.isGloas))

				elapsed := time.Since(start)
				require.Equal(t, true, elapsed >= tc.minimum && elapsed <= tc.maximum)
				wg.Wait()
			})
		})
	}

	t.Run("canceled context", func(t *testing.T) {
		storage := newStorage(t)
		synctest.Test(t, func(t *testing.T) {
			service := newService(storage, time.Second)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			require.ErrorIs(t, service.waitForQuietColumns(ctx, root, 0, false), context.Canceled)
		})
	})
}

func TestShouldReconstruct(t *testing.T) {
	const blobCount = 1

	require.NoError(t, kzg.Start())
	roBlock, _, sidecars := util.GenerateTestFuluBlockWithSidecars(t, blobCount)
	root := roBlock.Root()
	minimumCount := peerdas.MinimumColumnCountToReconstruct()

	testCases := []struct {
		name              string
		custodyGroupCount uint64
		storedCount       uint64
		expected          bool
	}{
		{name: "supernode, not enough columns", custodyGroupCount: fieldparams.NumberOfColumns, storedCount: minimumCount - 1, expected: false},
		{name: "supernode, exactly enough columns", custodyGroupCount: fieldparams.NumberOfColumns, storedCount: minimumCount, expected: true},
		{name: "supernode, all columns", custodyGroupCount: fieldparams.NumberOfColumns, storedCount: fieldparams.NumberOfColumns, expected: false},
		{name: "semi-supernode, enough columns, but not all the sampled ones", custodyGroupCount: minimumCount, storedCount: minimumCount, expected: true},
		{name: "all sampled columns, but not all columns", custodyGroupCount: minimumCount + 1, storedCount: fieldparams.NumberOfColumns - 1, expected: false},
		{name: "one more column than semi-supernode", custodyGroupCount: minimumCount + 1, storedCount: minimumCount, expected: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			storage := filesystem.NewEphemeralDataColumnStorage(t)
			require.NoError(t, storage.Save(sidecars[:tc.storedCount]))

			service := NewService(t.Context(), WithP2P(newCustodyP2P(t, tc.custodyGroupCount)), WithDataColumnStorage(storage))

			actual, err := service.shouldReconstruct(root)
			require.NoError(t, err)
			require.Equal(t, tc.expected, actual)
		})
	}

	t.Run("semi-supernode, exactly the sampled columns", func(t *testing.T) {
		storage := filesystem.NewEphemeralDataColumnStorage(t)
		service := NewService(t.Context(), WithP2P(newCustodyP2P(t, minimumCount)), WithDataColumnStorage(storage))

		columnIndicesToSample, err := service.columnIndicesToSample()
		require.NoError(t, err)
		require.Equal(t, minimumCount, uint64(len(columnIndicesToSample)))

		sampled := make([]blocks.VerifiedRODataColumn, 0, len(columnIndicesToSample))
		for _, sidecar := range sidecars {
			if columnIndicesToSample[sidecar.Index()] {
				sampled = append(sampled, sidecar)
			}
		}
		require.NoError(t, storage.Save(sampled))

		actual, err := service.shouldReconstruct(root)
		require.NoError(t, err)
		require.Equal(t, false, actual)
	})
}

// newCustodyP2P returns a test P2P service with the given custody group count.
func newCustodyP2P(t *testing.T, custodyGroupCount uint64) *p2ptest.TestP2P {
	p2p := p2ptest.NewTestP2P(t)
	_, _, err := p2p.UpdateCustodyInfo(0, custodyGroupCount)
	require.NoError(t, err)

	return p2p
}

// newSupernodeP2P returns a test P2P service with custody of all the columns.
func newSupernodeP2P(t *testing.T) *p2ptest.TestP2P {
	return newCustodyP2P(t, fieldparams.NumberOfColumns)
}
