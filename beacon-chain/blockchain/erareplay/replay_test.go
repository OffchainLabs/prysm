package erareplay_test

import (
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache/depositsnapshot"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/das"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/filesystem"
	testDB "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution"
	mockExecution "github.com/OffchainLabs/prysm/v7/beacon-chain/execution/testing"
	doublylinkedtree "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/doubly-linked-tree"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/blstoexec"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/voluntaryexits"
	p2pTesting "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	p2ptypes "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stategen"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz/detect"
	"github.com/OffchainLabs/prysm/v7/genesis"
	pb "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/era"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/common"
	"github.com/sirupsen/logrus"
)

const shortEpochs = 4

var eraName = regexp.MustCompile(`^mainnet-(\d{5})-[0-9a-f]{8}\.era$`)

func eraFiles(t *testing.T, dir string) map[uint64]string {
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	files := make(map[uint64]string)
	for _, e := range entries {
		m := eraName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		n, err := strconv.ParseUint(m[1], 10, 64)
		require.NoError(t, err)
		files[n] = filepath.Join(dir, e.Name())
	}
	return files
}

func pickEra(t *testing.T, files map[uint64]string) uint64 {
	if s := os.Getenv("PRYSM_ERA_NUMBER"); s != "" {
		n, err := strconv.ParseUint(s, 10, 64)
		require.NoError(t, err)
		return n
	}
	var pairs []uint64
	for n := range files {
		if _, ok := files[n+1]; ok {
			pairs = append(pairs, n)
		}
	}
	require.NotEqual(t, 0, len(pairs), "no pair of consecutive era files")
	sort.Slice(pairs, func(i, j int) bool { return pairs[i] < pairs[j] })
	seed := uint64(time.Now().UnixNano())
	n := pairs[rand.New(rand.NewPCG(seed, 0)).IntN(len(pairs))]
	t.Logf("Picked era %d from pairs %v with seed %d (set PRYSM_ERA_NUMBER=%d to repeat)", n, pairs, seed, n)
	return n
}

type syncingEngine struct {
	*mockExecution.EngineClient
}

func (*syncingEngine) NewPayload(context.Context, interfaces.ExecutionData, []common.Hash, *common.Hash, pb.ExecutionRequester) ([]byte, error) {
	return nil, execution.ErrAcceptedSyncingPayloadStatus
}

func openEra(t *testing.T, path string) *era.File {
	f, err := era.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, f.Close()) })
	return f
}

func eraState(t *testing.T, f *era.File) state.BeaconState {
	b, err := f.State()
	require.NoError(t, err)
	st, err := detect.UnmarshalState(b)
	require.NoError(t, err)
	require.Equal(t, f.StateSlot(), st.Slot())
	return st
}

func eraBlock(t *testing.T, f *era.File, slot primitives.Slot) blocks.ROBlock {
	raw, err := f.Block(slot)
	require.NoError(t, err)
	require.NotNil(t, raw, "no era block at slot %d", slot)
	cf, err := detect.FromBlock(raw)
	require.NoError(t, err)
	sb, err := cf.UnmarshalBeaconBlock(raw)
	require.NoError(t, err)
	rb, err := blocks.NewROBlock(sb)
	require.NoError(t, err)
	require.Equal(t, slot, rb.Block().Slot())
	return rb
}

// originBlock returns the era block whose root matches the latest block header of the era state.
// An era state includes the block at its own slot when that slot is not empty, and that block is the first block of
// the next era.
func originBlock(t *testing.T, st state.BeaconState, cur, next *era.File) blocks.ROBlock {
	h := st.LatestBlockHeader()
	var b blocks.ROBlock
	if h.Slot == st.Slot() {
		b = eraBlock(t, next, h.Slot)
	} else {
		b = eraBlock(t, cur, h.Slot)
	}
	if [32]byte(h.StateRoot) == [32]byte{} {
		sr, err := st.HashTreeRoot(context.Background())
		require.NoError(t, err)
		h.StateRoot = sr[:]
	}
	hr, err := h.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, hr, b.Root(), "era state latest header root vs block root at slot %d", h.Slot)
	return b
}

func newNode(t *testing.T, origin state.BeaconState, originBlock blocks.ROBlock) (*blockchain.Service, *filesystem.BlobStorage) {
	// The services outlive t.Context(): their Stop runs in a cleanup.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	db := testDB.SetupDB(t)
	// As the beacon node does before checkpoint sync: without a genesis block, MigrateToCold fails.
	genesis.StoreEmbeddedDuringTest(t, params.MainnetName)
	require.NoError(t, db.EnsureEmbeddedGenesis(ctx))
	stateBytes, err := origin.MarshalSSZ()
	require.NoError(t, err)
	blockBytes, err := originBlock.MarshalSSZ()
	require.NoError(t, err)
	require.NoError(t, db.SaveOrigin(ctx, stateBytes, blockBytes))

	fc := doublylinkedtree.New()
	sg := stategen.New(db, fc)
	cp, err := db.FinalizedCheckpoint(ctx)
	require.NoError(t, err)
	fst, err := sg.StateByRoot(ctx, [32]byte(cp.Root))
	require.NoError(t, err)
	fc.SetGenesisTime(fst.GenesisTime())
	fc.SetBalancesByRooter(sg.ActiveNonSlashedBalancesByRoot)

	depositCache, err := depositsnapshot.New()
	require.NoError(t, err)
	attPool := attestations.NewPool()
	attSrv, err := attestations.NewService(ctx, &attestations.Config{Pool: attPool})
	require.NoError(t, err)
	blobs := filesystem.NewEphemeralBlobStorage(t)
	svc, err := blockchain.NewService(ctx,
		blockchain.WithDatabase(db),
		blockchain.WithForkChoiceStore(fc),
		blockchain.WithStateGen(sg),
		blockchain.WithFinalizedStateAtStartUp(fst),
		blockchain.WithGenesisTime(fst.GenesisTime()),
		blockchain.WithClockSynchronizer(startup.NewClockSynchronizer()),
		blockchain.WithExecutionEngineCaller(&syncingEngine{EngineClient: &mockExecution.EngineClient{}}),
		blockchain.WithAttestationService(attSrv),
		blockchain.WithAttestationPool(attPool),
		blockchain.WithSlashingPool(slashings.NewPool()),
		blockchain.WithExitPool(voluntaryexits.NewPool()),
		blockchain.WithBLSToExecPool(blstoexec.NewPool()),
		blockchain.WithDepositCache(depositCache),
		blockchain.WithProposerPreferencesCache(cache.NewProposerPreferencesCache()),
		blockchain.WithSubscribedValidatorsCache(cache.NewSubscribedValidatorsCache()),
		blockchain.WithPayloadIDCache(cache.NewPayloadIDCache()),
		blockchain.WithStateNotifier(&mock.MockStateNotifier{}),
		blockchain.WithBlobStorage(blobs),
		blockchain.WithDataColumnStorage(filesystem.NewEphemeralDataColumnStorage(t)),
		blockchain.WithSyncChecker(mock.MockChecker{}),
		blockchain.WithP2PBroadcaster(&p2pTesting.TestP2P{}),
	)
	require.NoError(t, err)
	require.NoError(t, svc.StartFromSavedState(fst))
	t.Cleanup(func() { require.NoError(t, svc.Stop()) })
	return svc, blobs
}

// requireOutsideRetention fails when blocks up to the slot may need sidecars, which the test does not have.
// Both windows end at the current slot, so the newest slot decides for every older one.
func requireOutsideRetention(t *testing.T, svc *blockchain.Service, newest primitives.Slot) das.RetentionChecker {
	needs, err := das.NewSyncNeeds(svc.CurrentSlot, nil, nil, 0)
	require.NoError(t, err)
	retainBlobs := needs.BlobRetentionChecker()
	if retainBlobs(newest) || needs.DataColumnRetentionChecker()(newest) ||
		params.WithinDAPeriod(slots.ToEpoch(newest), slots.ToEpoch(svc.CurrentSlot())) {
		t.Fatalf("Era too recent: slot %d is inside the sidecar retention window", newest)
	}
	return retainBlobs
}

// TestReplayMainnetEra loads the state of era N as a checkpoint origin, imports the blocks of era N+1 the way
// initial sync does, and compares the result with the state of era N+1. When the file of era N+2 is present, the
// first block of era N+2 is imported too, so that the era boundary transition is checked.
// PRYSM_ERA_DIR names a directory with mainnet era files. PRYSM_ERA_NUMBER fixes N.
// With -short, only the first few epochs are imported.
func TestReplayMainnetEra(t *testing.T) {
	dir := os.Getenv("PRYSM_ERA_DIR")
	if dir == "" {
		t.Skip("PRYSM_ERA_DIR is not set")
	}
	files := eraFiles(t, dir)
	n := pickEra(t, files)
	require.NotEqual(t, "", files[n], "era %d not in %s", n, dir)
	require.NotEqual(t, "", files[n+1], "era %d not in %s", n+1, dir)
	level := logrus.GetLevel()
	logrus.SetLevel(logrus.WarnLevel)
	t.Cleanup(func() { logrus.SetLevel(level) })

	cur := openEra(t, files[n])
	next := openEra(t, files[n+1])
	slotsPerEra := primitives.Slot(params.BeaconConfig().SlotsPerHistoricalRoot)
	require.Equal(t, primitives.Slot(n)*slotsPerEra, cur.StateSlot())
	require.Equal(t, primitives.Slot(n+1)*slotsPerEra, next.StateSlot())
	eraEnd := next.StateSlot()

	st := eraState(t, cur)
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GenesisValidatorsRoot = [32]byte(st.GenesisValidatorsRoot())
	params.OverrideBeaconConfig(cfg)
	p2ptypes.InitializeDataMaps()

	origin := originBlock(t, st, cur, next)
	if origin.Version() != st.Version() {
		t.Skipf("Era %d state is %s but its latest block at slot %d is %s: SaveOrigin needs both in the same fork",
			n, version.String(st.Version()), origin.Block().Slot(), version.String(origin.Version()))
	}
	var toImport []primitives.Slot
	for _, s := range next.BlockSlots() {
		if s > origin.Block().Slot() {
			toImport = append(toImport, s)
		}
	}
	require.NotEqual(t, 0, len(toImport))
	shortEnd := toImport[0] + shortEpochs*params.BeaconConfig().SlotsPerEpoch
	if testing.Short() {
		for len(toImport) > 0 && toImport[len(toImport)-1] >= shortEnd {
			toImport = toImport[:len(toImport)-1]
		}
	}

	var after *era.File
	if p := files[n+2]; p != "" && !testing.Short() {
		after = openEra(t, p)
	}
	newest := toImport[len(toImport)-1]
	if after != nil {
		newest = eraEnd
	}

	svc, blobs := newNode(t, st, origin)
	st = nil
	ctx := t.Context()
	retainBlobs := requireOutsideRetention(t, svc, newest)
	// The nil verifier is only reached for a block inside the retention window, which requireOutsideRetention rules out.
	avs := das.NewLazilyPersistentStore(blobs, nil, retainBlobs)

	importBatch := func(batch []blocks.ROBlock) {
		last := batch[len(batch)-1]
		if err := svc.ReceiveBlockBatch(ctx, batch, nil, avs); err != nil {
			repeat := "PRYSM_ERA_NUMBER=" + strconv.FormatUint(n, 10)
			if last.Block().Slot() < shortEnd {
				repeat += " with -short"
			}
			t.Fatalf("Era %d: batch of %d blocks at slots [%d, %d] failed: %v. Repeat with %s",
				n, len(batch), batch[0].Block().Slot(), last.Block().Slot(), err, repeat)
		}
		headRoot, err := svc.HeadRoot(ctx)
		require.NoError(t, err)
		require.Equal(t, last.Root(), [32]byte(headRoot))
	}

	imported := 0
	start := time.Now()
	// Initial sync requests 64-slot windows that start at an epoch boundary when the head is at one.
	batchSlots := 2 * params.BeaconConfig().SlotsPerEpoch
	for i := 0; i < len(toImport); {
		window := toImport[i] / batchSlots
		var batch []blocks.ROBlock
		for ; i < len(toImport) && toImport[i]/batchSlots == window; i++ {
			batch = append(batch, eraBlock(t, next, toImport[i]))
		}
		importBatch(batch)
		imported += len(batch)
		if e := slots.ToEpoch(batch[0].Block().Slot()); e%32 == 0 {
			t.Logf("Epoch %d: %d blocks imported, finalized epoch %d", e, imported, svc.FinalizedCheckpt().Epoch)
		}
	}
	lastSlot := toImport[len(toImport)-1]
	span := lastSlot - origin.Block().Slot()
	summary := func(check string) {
		d := time.Since(start)
		t.Logf("Imported %d blocks over slots (%d, %d], %d empty, %.1f slots/s; final check: %s",
			len(toImport), origin.Block().Slot(), lastSlot, int(span)-len(toImport), float64(span)/d.Seconds(), check)
	}
	if testing.Short() {
		summary("per-block state roots")
		return
	}

	want := eraState(t, next)
	hs, err := svc.HeadState(ctx)
	require.NoError(t, err)
	got := hs.Copy()
	if got.Slot() < eraEnd-1 {
		got, err = transition.ProcessSlots(ctx, got, eraEnd-1)
		require.NoError(t, err)
	}
	gotRoot, err := got.HashTreeRoot(ctx)
	require.NoError(t, err)
	require.Equal(t, [32]byte(want.StateRoots()[(eraEnd-1)%slotsPerEra]), gotRoot, "state root at slot %d", eraEnd-1)

	var check string
	switch {
	case want.LatestBlockHeader().Slot < eraEnd:
		got, err = transition.ProcessSlots(ctx, got, eraEnd)
		require.NoError(t, err)
		check = "empty boundary slot, full state root"
	case after != nil:
		importBatch([]blocks.ROBlock{eraBlock(t, after, eraEnd)})
		got, err = svc.HeadState(ctx)
		require.NoError(t, err)
		check = "boundary block from era " + strconv.FormatUint(n+2, 10) + ", full state root"
	default:
		t.Logf("Era %d is not in %s: the era boundary transition was not checked", n+2, dir)
		summary("state root at slot " + strconv.FormatUint(uint64(eraEnd-1), 10))
		return
	}
	wantRoot, err := want.HashTreeRoot(ctx)
	require.NoError(t, err)
	gotRoot, err = got.HashTreeRoot(ctx)
	require.NoError(t, err)
	require.Equal(t, wantRoot, gotRoot, "state root at era boundary slot %d", eraEnd)
	summary(check)
}
