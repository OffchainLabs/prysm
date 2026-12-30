package lookup

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	chainMock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db"
	testDB "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	doublylinkedtree "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/doubly-linked-tree"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	statenative "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stategen"
	mockstategen "github.com/OffchainLabs/prysm/v7/beacon-chain/state/stategen/mock"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/proto/dbval"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func TestGetState(t *testing.T) {
	ctx := t.Context()

	headSlot := primitives.Slot(123)
	fillSlot := func(state *ethpb.BeaconState) error {
		state.Slot = headSlot
		return nil
	}
	newBeaconState, err := util.NewBeaconState(util.FillRootsNaturalOpt, fillSlot)
	require.NoError(t, err)
	stateRoot, err := newBeaconState.HashTreeRoot(ctx)
	require.NoError(t, err)

	t.Run("head", func(t *testing.T) {
		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{State: newBeaconState},
		}

		s, err := p.State(ctx, []byte("head"))
		require.NoError(t, err)
		sRoot, err := s.HashTreeRoot(ctx)
		require.NoError(t, err)
		assert.DeepEqual(t, stateRoot, sRoot)
	})

	t.Run("genesis", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.ConfigName = "test"
		params.OverrideBeaconConfig(cfg)

		db := testDB.SetupDB(t)
		b := util.NewBeaconBlock()
		b.Block.StateRoot = bytesutil.PadTo([]byte("foo"), 32)
		util.SaveBlock(t, ctx, db, b)
		r, err := b.Block.HashTreeRoot()
		require.NoError(t, err)

		bs, err := util.NewBeaconState(func(state *ethpb.BeaconState) error {
			state.BlockRoots[0] = r[:]
			return nil
		})
		require.NoError(t, err)
		newStateRoot, err := bs.HashTreeRoot(ctx)
		require.NoError(t, err)

		require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: r[:]}))
		require.NoError(t, db.SaveGenesisBlockRoot(ctx, r))
		require.NoError(t, db.SaveState(ctx, bs, r))

		cc := &mockstategen.CanonicalChecker{Is: true}
		cs := &mockstategen.CurrentSlotter{Slot: bs.Slot() + 1}
		ch := stategen.NewCanonicalHistory(db, cc, cs)
		currentSlot := primitives.Slot(0)
		p := BeaconDbStater{
			BeaconDB:           db,
			ReplayerBuilder:    ch,
			GenesisTimeFetcher: &chainMock.ChainService{Slot: &currentSlot},
			ChainInfoFetcher:   &chainMock.ChainService{State: bs},
		}

		s, err := p.State(ctx, []byte("genesis"))
		require.NoError(t, err)
		sRoot, err := s.HashTreeRoot(ctx)
		require.NoError(t, err)
		assert.DeepEqual(t, newStateRoot, sRoot)
	})

	t.Run("finalized", func(t *testing.T) {
		stateGen := mockstategen.NewService()
		replayer := mockstategen.NewReplayerBuilder()
		replayer.SetMockStateForSlot(newBeaconState, params.BeaconConfig().SlotsPerEpoch*10)
		stateGen.StatesByRoot[stateRoot] = newBeaconState

		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{
				FinalizedCheckPoint: &ethpb.Checkpoint{
					Root:  stateRoot[:],
					Epoch: 10,
				},
			},
			StateGenService: stateGen,
			ReplayerBuilder: replayer,
		}

		s, err := p.State(ctx, []byte("finalized"))
		require.NoError(t, err)
		sRoot, err := s.HashTreeRoot(ctx)
		require.NoError(t, err)
		assert.Equal(t, stateRoot, sRoot)
	})

	t.Run("justified", func(t *testing.T) {
		stateGen := mockstategen.NewService()
		replayer := mockstategen.NewReplayerBuilder()
		replayer.SetMockStateForSlot(newBeaconState, params.BeaconConfig().SlotsPerEpoch*10)
		stateGen.StatesByRoot[stateRoot] = newBeaconState

		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{
				CurrentJustifiedCheckPoint: &ethpb.Checkpoint{
					Root:  stateRoot[:],
					Epoch: 10,
				},
			},
			StateGenService: stateGen,
			ReplayerBuilder: replayer,
		}

		s, err := p.State(ctx, []byte("justified"))
		require.NoError(t, err)
		sRoot, err := s.HashTreeRoot(ctx)
		require.NoError(t, err)
		assert.DeepEqual(t, stateRoot, sRoot)
	})

	t.Run("hex", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = cfg.FarFutureEpoch
		params.OverrideBeaconConfig(cfg)
		hex := "0x" + strings.Repeat("0", 63) + "1"
		root, err := hexutil.Decode(hex)
		require.NoError(t, err)
		stateGen := mockstategen.NewService()
		stateGen.StatesByRoot[bytesutil.ToBytes32(root)] = newBeaconState

		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{State: newBeaconState},
			StateGenService:  stateGen,
		}

		s, err := p.State(ctx, []byte(hex))
		require.NoError(t, err)
		sRoot, err := s.HashTreeRoot(ctx)
		require.NoError(t, err)
		assert.DeepEqual(t, stateRoot, sRoot)
	})

	t.Run("root", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = cfg.FarFutureEpoch
		params.OverrideBeaconConfig(cfg)
		stateId, err := hexutil.Decode("0x" + strings.Repeat("0", 63) + "1")
		require.NoError(t, err)
		stateGen := mockstategen.NewService()
		stateGen.StatesByRoot[bytesutil.ToBytes32(stateId)] = newBeaconState

		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{State: newBeaconState},
			StateGenService:  stateGen,
		}

		s, err := p.State(ctx, stateId)
		require.NoError(t, err)
		sRoot, err := s.HashTreeRoot(ctx)
		require.NoError(t, err)
		assert.DeepEqual(t, stateRoot, sRoot)
	})

	t.Run("root not found", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = cfg.FarFutureEpoch
		params.OverrideBeaconConfig(cfg)
		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{State: newBeaconState},
		}
		stateId, err := hexutil.Decode("0x" + strings.Repeat("f", 64))
		require.NoError(t, err)
		_, err = p.State(ctx, stateId)
		require.ErrorContains(t, "state not found in the last 8192 state roots", err)
	})

	t.Run("slot", func(t *testing.T) {
		p := BeaconDbStater{
			GenesisTimeFetcher: &chainMock.ChainService{Slot: &headSlot},
			ChainInfoFetcher: &chainMock.ChainService{
				CanonicalRoots: map[[32]byte]bool{
					bytesutil.ToBytes32(newBeaconState.LatestBlockHeader().ParentRoot): true,
				},
				State: newBeaconState,
			},
			ReplayerBuilder: mockstategen.NewReplayerBuilder(mockstategen.WithMockState(newBeaconState)),
		}

		s, err := p.State(ctx, []byte(strconv.FormatUint(uint64(headSlot), 10)))
		require.NoError(t, err)
		sRoot, err := s.HashTreeRoot(ctx)
		require.NoError(t, err)
		assert.Equal(t, stateRoot, sRoot)
	})

	t.Run("invalid_state", func(t *testing.T) {
		p := BeaconDbStater{}
		_, err := p.State(ctx, []byte("foo"))
		require.ErrorContains(t, "could not parse state ID", err)
	})
}

func TestGetStateRoot(t *testing.T) {
	ctx := t.Context()

	headSlot := primitives.Slot(123)
	fillSlot := func(state *ethpb.BeaconState) error {
		state.Slot = headSlot
		return nil
	}
	newBeaconState, err := util.NewBeaconState(util.FillRootsNaturalOpt, fillSlot)
	require.NoError(t, err)
	stateRoot, err := newBeaconState.HashTreeRoot(ctx)
	require.NoError(t, err)

	t.Run("head", func(t *testing.T) {
		b := util.NewBeaconBlock()
		b.Block.StateRoot = stateRoot[:]
		wsb, err := blocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{
				State: newBeaconState,
				Block: wsb,
			},
		}

		s, err := p.StateRoot(ctx, []byte("head"))
		require.NoError(t, err)
		assert.DeepEqual(t, stateRoot[:], s)
	})
	t.Run("genesis", func(t *testing.T) {
		db := testDB.SetupDB(t)
		b := util.NewBeaconBlock()
		util.SaveBlock(t, ctx, db, b)
		r, err := b.Block.HashTreeRoot()
		require.NoError(t, err)

		bs, err := util.NewBeaconState(func(state *ethpb.BeaconState) error {
			state.BlockRoots[0] = r[:]
			return nil
		})
		require.NoError(t, err)

		require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: r[:]}))
		require.NoError(t, db.SaveGenesisBlockRoot(ctx, r))
		require.NoError(t, db.SaveState(ctx, bs, r))

		p := BeaconDbStater{
			BeaconDB: db,
		}

		s, err := p.StateRoot(ctx, []byte("genesis"))
		require.NoError(t, err)
		genesisBlock, err := db.GenesisBlock(ctx)
		require.NoError(t, err)
		sr := genesisBlock.Block().StateRoot()
		assert.DeepEqual(t, sr[:], s)
	})
	t.Run("finalized", func(t *testing.T) {
		db := testDB.SetupDB(t)
		genesis := bytesutil.ToBytes32([]byte("genesis"))
		require.NoError(t, db.SaveGenesisBlockRoot(ctx, genesis))
		blk := util.NewBeaconBlock()
		blk.Block.ParentRoot = genesis[:]
		blk.Block.Slot = params.BeaconConfig().SlotsPerEpoch * 5
		root, err := blk.Block.HashTreeRoot()
		require.NoError(t, err)
		cp := &ethpb.Checkpoint{
			Epoch: 5,
			Root:  root[:],
		}
		// a valid chain is required to save finalized checkpoint.
		util.SaveBlock(t, ctx, db, blk)
		st, err := util.NewBeaconState()
		require.NoError(t, err)
		require.NoError(t, st.SetSlot(1))
		// a state is required to save checkpoint
		require.NoError(t, db.SaveState(ctx, st, root))
		require.NoError(t, db.SaveFinalizedCheckpoint(ctx, cp))

		p := BeaconDbStater{
			BeaconDB: db,
		}

		s, err := p.StateRoot(ctx, []byte("finalized"))
		require.NoError(t, err)
		assert.DeepEqual(t, blk.Block.StateRoot, s)
	})
	t.Run("justified", func(t *testing.T) {
		db := testDB.SetupDB(t)
		genesis := bytesutil.ToBytes32([]byte("genesis"))
		require.NoError(t, db.SaveGenesisBlockRoot(ctx, genesis))
		blk := util.NewBeaconBlock()
		blk.Block.ParentRoot = genesis[:]
		blk.Block.Slot = params.BeaconConfig().SlotsPerEpoch * 5
		root, err := blk.Block.HashTreeRoot()
		require.NoError(t, err)
		cp := &ethpb.Checkpoint{
			Epoch: 5,
			Root:  root[:],
		}
		// a valid chain is required to save finalized checkpoint.
		util.SaveBlock(t, ctx, db, blk)
		st, err := util.NewBeaconState()
		require.NoError(t, err)
		require.NoError(t, st.SetSlot(1))
		// a state is required to save checkpoint
		require.NoError(t, db.SaveState(ctx, st, root))
		require.NoError(t, db.SaveJustifiedCheckpoint(ctx, cp))

		p := BeaconDbStater{
			BeaconDB: db,
		}

		s, err := p.StateRoot(ctx, []byte("justified"))
		require.NoError(t, err)
		assert.DeepEqual(t, blk.Block.StateRoot, s)
	})
	t.Run("hex", func(t *testing.T) {
		hex := "0x" + strings.Repeat("0", 63) + "1"

		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{State: newBeaconState},
		}

		s, err := p.StateRoot(ctx, []byte(hex))
		require.NoError(t, err)
		expected, err := hexutil.Decode(hex)
		require.NoError(t, err)
		assert.DeepEqual(t, expected, s)
	})
	t.Run("hex not found", func(t *testing.T) {
		hex := "0x" + strings.Repeat("f", 64)

		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{State: newBeaconState},
		}

		_, err = p.StateRoot(ctx, []byte(hex))
		require.ErrorContains(t, "state root not found in the last 8192 state roots", err)
	})
	t.Run("bytes", func(t *testing.T) {
		root, err := hexutil.Decode("0x" + strings.Repeat("0", 63) + "1")
		require.NoError(t, err)

		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{State: newBeaconState},
		}

		s, err := p.StateRoot(ctx, root)
		require.NoError(t, err)
		assert.DeepEqual(t, root, s)
	})
	t.Run("bytes not found", func(t *testing.T) {
		root, err := hexutil.Decode("0x" + strings.Repeat("f", 64))
		require.NoError(t, err)

		p := BeaconDbStater{
			ChainInfoFetcher: &chainMock.ChainService{State: newBeaconState},
		}

		_, err = p.StateRoot(ctx, root)
		require.ErrorContains(t, "state root not found in the last 8192 state roots", err)
	})
	t.Run("slot", func(t *testing.T) {
		db := testDB.SetupDB(t)
		genesis := bytesutil.ToBytes32([]byte("genesis"))
		require.NoError(t, db.SaveGenesisBlockRoot(ctx, genesis))
		blk := util.NewBeaconBlock()
		blk.Block.ParentRoot = genesis[:]
		blk.Block.Slot = 40
		root, err := blk.Block.HashTreeRoot()
		require.NoError(t, err)
		util.SaveBlock(t, ctx, db, blk)
		st, err := util.NewBeaconState()
		require.NoError(t, err)
		require.NoError(t, st.SetSlot(1))
		// a state is required to save checkpoint
		require.NoError(t, db.SaveState(ctx, st, root))

		slot := primitives.Slot(40)
		p := BeaconDbStater{
			GenesisTimeFetcher: &chainMock.ChainService{Slot: &slot},
			ChainInfoFetcher:   &chainMock.ChainService{},
			BeaconDB:           db,
		}

		s, err := p.StateRoot(ctx, []byte(strconv.FormatUint(uint64(slot), 10)))
		require.NoError(t, err)
		assert.DeepEqual(t, blk.Block.StateRoot, s)
	})
	t.Run("slot too big", func(t *testing.T) {
		p := BeaconDbStater{
			GenesisTimeFetcher: &chainMock.ChainService{
				Genesis: time.Now(),
			},
		}
		_, err := p.StateRoot(ctx, []byte(strconv.FormatUint(1, 10)))
		assert.ErrorContains(t, "slot cannot be in the future", err)
		// The state does not exist, so callers must be able to map this to a 404.
		var notFoundErr *StateNotFoundError
		assert.Equal(t, true, errors.As(err, &notFoundErr))
	})
	t.Run("no block at slot", func(t *testing.T) {
		db := testDB.SetupDB(t)
		slot := primitives.Slot(40)
		replayer := mockstategen.NewReplayerBuilder()
		replayer.SetMockStateForSlot(newBeaconState, slot)
		p := BeaconDbStater{
			GenesisTimeFetcher: &chainMock.ChainService{Slot: &slot},
			ChainInfoFetcher:   &chainMock.ChainService{},
			BeaconDB:           db,
			ReplayerBuilder:    replayer,
		}

		s, err := p.StateRoot(ctx, []byte(strconv.FormatUint(uint64(slot), 10)))
		require.NoError(t, err)
		assert.DeepEqual(t, stateRoot[:], s)
	})

	t.Run("invalid state", func(t *testing.T) {
		p := BeaconDbStater{}
		_, err := p.StateRoot(ctx, []byte("foo"))
		require.ErrorContains(t, "could not parse state ID", err)
	})
}

func TestNewStateNotFoundError(t *testing.T) {
	stateRoot := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f, 0x20}
	e := NewStateNotFoundError(100, stateRoot)
	assert.Equal(t, "state not found in the last 100 state roots, looking for state root: 0x0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20", e.message)
}

func TestStateBySlot_FutureSlot(t *testing.T) {
	slot := primitives.Slot(100)
	p := BeaconDbStater{GenesisTimeFetcher: &chainMock.ChainService{Slot: &slot}}
	_, err := p.StateBySlot(t.Context(), 101)
	assert.ErrorContains(t, "requested slot is in the future", err)
	// The state does not exist, so callers must be able to map this to a 404.
	var notFoundErr *StateNotFoundError
	assert.Equal(t, true, errors.As(err, &notFoundErr))
}

func TestStateBySlot_AfterHeadSlot(t *testing.T) {
	headSt, err := statenative.New(&ethpb.BeaconState{Slot: 100})
	require.NoError(t, err)
	slotSt, err := statenative.New(&ethpb.BeaconState{Slot: 101})
	require.NoError(t, err)
	currentSlot := primitives.Slot(102)
	mock := &chainMock.ChainService{State: headSt, Slot: &currentSlot}
	mockReplayer := mockstategen.NewReplayerBuilder()
	mockReplayer.SetMockStateForSlot(slotSt, 101)
	p := BeaconDbStater{ChainInfoFetcher: mock, GenesisTimeFetcher: mock, ReplayerBuilder: mockReplayer}
	st, err := p.StateBySlot(t.Context(), 101)
	require.NoError(t, err)
	assert.Equal(t, primitives.Slot(101), st.Slot())
}

func TestStateBySlot_EarlierThanEarliestAvailableSlot(t *testing.T) {
	ctx := t.Context()
	db := testDB.SetupDB(t)
	target := primitives.Slot(100)

	genesisRoot := bytesutil.ToBytes32([]byte("genesis"))
	require.NoError(t, db.SaveGenesisBlockRoot(ctx, genesisRoot))

	b := util.NewBeaconBlock()
	b.Block.ParentRoot = genesisRoot[:]
	b.Block.Slot = target + 2
	util.SaveBlock(t, ctx, db, b)

	currentSlot := target + 3
	p := BeaconDbStater{
		BeaconDB:           db,
		GenesisTimeFetcher: &chainMock.ChainService{Slot: &currentSlot},
	}

	_, err := p.StateBySlot(ctx, target)
	require.ErrorContains(t, fmt.Sprintf("earliest available slot is %d", b.Block.Slot), err)
	var stateNotFoundErr *StateNotFoundError
	require.Equal(t, true, errors.As(err, &stateNotFoundErr))
}

func TestStateBySlot_BeforeBackfillLowSlot(t *testing.T) {
	ctx := t.Context()
	db := testDB.SetupDB(t)
	target := primitives.Slot(100)

	genesisRoot := bytesutil.ToBytes32([]byte("genesis"))
	require.NoError(t, db.SaveGenesisBlockRoot(ctx, genesisRoot))

	lowSlot := target + 1
	require.NoError(t, db.SaveBackfillStatus(ctx, &dbval.BackfillStatus{LowSlot: uint64(lowSlot)}))

	currentSlot := lowSlot + 1
	p := BeaconDbStater{
		BeaconDB:           db,
		GenesisTimeFetcher: &chainMock.ChainService{Slot: &currentSlot},
	}

	_, err := p.StateBySlot(ctx, target)
	require.ErrorContains(t, fmt.Sprintf("backfill starts at slot %d", lowSlot), err)
	var stateNotFoundErr *StateNotFoundError
	require.Equal(t, true, errors.As(err, &stateNotFoundErr))
}

func TestStateBySlot_ReplayNoDataForSlotReturnsNotFound(t *testing.T) {
	target := primitives.Slot(100)
	currentSlot := target + 1
	mock := &chainMock.ChainService{Slot: &currentSlot}
	mockReplayer := mockstategen.NewReplayerBuilder()
	mockReplayer.SetMockSlotError(target, errors.Wrap(stategen.ErrNoDataForSlot, fmt.Sprintf("slot %d not in db due to checkpoint sync", target)))

	p := BeaconDbStater{
		GenesisTimeFetcher: mock,
		ReplayerBuilder:    mockReplayer,
	}

	_, err := p.StateBySlot(t.Context(), target)
	require.ErrorContains(t, "historical data not available", err)
	var stateNotFoundErr *StateNotFoundError
	require.Equal(t, true, errors.As(err, &stateNotFoundErr))
}

type diffTreeLookupDB struct {
	db.ReadOnlyDatabase
	level     int
	slotErr   error
	readState state.BeaconState
	readErr   error
}

type nilDiffTreeState struct {
	state.BeaconState
}

func (*nilDiffTreeState) IsNil() bool {
	return true
}

func (d *diffTreeLookupDB) EarliestSlot(context.Context) (primitives.Slot, error) {
	return 0, db.ErrNotFound
}

func (d *diffTreeLookupDB) BackfillStatus(context.Context) (*dbval.BackfillStatus, error) {
	return nil, db.ErrNotFound
}

func (d *diffTreeLookupDB) SlotInDiffTree(primitives.Slot) (uint64, int, error) {
	return 0, d.level, d.slotErr
}

func (d *diffTreeLookupDB) StateBySlotFromDiffTree(context.Context, primitives.Slot) (state.BeaconState, error) {
	return d.readState, d.readErr
}

func histogramSampleCount(t *testing.T, path string) uint64 {
	t.Helper()
	var metric dto.Metric
	require.NoError(t, stateBySlotMilliseconds.WithLabelValues(path).(prometheus.Metric).Write(&metric))
	return metric.GetHistogram().GetSampleCount()
}

func diffTreeMissCount(t *testing.T, reason string) float64 {
	t.Helper()
	var metric dto.Metric
	require.NoError(t, stateFromDiffTreeMiss.WithLabelValues(reason).Write(&metric))
	return metric.GetCounter().GetValue()
}

func TestStateBySlot_DiffTreeMetrics(t *testing.T) {
	target := primitives.Slot(100)
	treeState, err := statenative.New(&ethpb.BeaconState{Slot: target})
	require.NoError(t, err)
	replayedState, err := statenative.New(&ethpb.BeaconState{Slot: target + 1})
	require.NoError(t, err)

	tests := []struct {
		name       string
		enabled    bool
		db         *diffTreeLookupDB
		missReason string
		path       string
		wantState  state.BeaconState
		replayErr  error
	}{
		{name: "tree hit", enabled: true, db: &diffTreeLookupDB{level: 0, readState: treeState}, path: pathDiffTree, wantState: treeState},
		{name: "non-boundary", enabled: true, db: &diffTreeLookupDB{level: -1}, missReason: missNotBoundary, path: pathReplay, wantState: replayedState},
		{name: "feature disabled", db: &diffTreeLookupDB{level: 0, readState: treeState}, missReason: "", path: pathReplay, wantState: replayedState},
		{name: "no database", enabled: true, missReason: "", path: pathReplay, wantState: replayedState},
		{name: "slot before offset", enabled: true, db: &diffTreeLookupDB{slotErr: errors.Wrap(db.ErrSlotBeforeOffset, "before offset")}, missReason: missSlotBeforeOffset, path: pathReplay, wantState: replayedState},
		{name: "slot lookup error", enabled: true, db: &diffTreeLookupDB{slotErr: errors.New("slot lookup failed")}, missReason: missError, path: pathReplay, wantState: replayedState},
		// kv wraps ErrNotFoundState for missing diffs and missing snapshots.
		{name: "wrapped not found", enabled: true, db: &diffTreeLookupDB{readErr: errors.Wrap(db.ErrNotFoundState, "missing tree state")}, missReason: missNotFound, path: pathReplay, wantState: replayedState},
		{name: "read error", enabled: true, db: &diffTreeLookupDB{readErr: errors.New("disk error")}, missReason: missError, path: pathReplay, wantState: replayedState},
		{name: "nil state", enabled: true, db: &diffTreeLookupDB{}, missReason: missNilState, path: pathReplay, wantState: replayedState},
		{name: "IsNil state", enabled: true, db: &diffTreeLookupDB{readState: &nilDiffTreeState{}}, missReason: missNilState, path: pathReplay, wantState: replayedState},
		{name: "failed replay", enabled: true, db: &diffTreeLookupDB{level: -1}, missReason: missNotBoundary, replayErr: errors.New("replay failed")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reset := features.InitWithReset(&features.Flags{EnableStateDiff: tc.enabled})
			defer reset()

			currentSlot := target
			replayer := mockstategen.NewReplayerBuilder()
			replayer.SetMockStateForSlot(replayedState, target)
			if tc.replayErr != nil {
				replayer.SetMockSlotError(target, tc.replayErr)
			}
			var beaconDB db.ReadOnlyDatabase
			if tc.db != nil {
				beaconDB = tc.db
			}
			p := BeaconDbStater{
				BeaconDB:           beaconDB,
				GenesisTimeFetcher: &chainMock.ChainService{Slot: &currentSlot},
				ReplayerBuilder:    replayer,
			}
			paths := []string{pathDiffTree, pathReplay}
			reasons := []string{missNotBoundary, missSlotBeforeOffset, missNotFound, missError, missNilState}
			beforePaths := make(map[string]uint64, len(paths))
			beforeMisses := make(map[string]float64, len(reasons))
			for _, path := range paths {
				beforePaths[path] = histogramSampleCount(t, path)
			}
			for _, reason := range reasons {
				beforeMisses[reason] = diffTreeMissCount(t, reason)
			}

			got, err := p.StateBySlot(t.Context(), target)
			if tc.replayErr != nil {
				require.ErrorContains(t, tc.replayErr.Error(), err)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.wantState, got)
			}
			for _, path := range paths {
				want := beforePaths[path]
				if path == tc.path {
					want++
				}
				require.Equal(t, want, histogramSampleCount(t, path))
			}
			for _, reason := range reasons {
				want := beforeMisses[reason]
				if reason == tc.missReason {
					want++
				}
				require.Equal(t, want, diffTreeMissCount(t, reason))
			}
		})
	}
}

func TestStateByEpoch(t *testing.T) {
	ctx := t.Context()
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	t.Run("current epoch uses head state", func(t *testing.T) {
		// Head is at slot 5 (epoch 0), requesting epoch 0
		headSlot := primitives.Slot(5)
		headSt, err := statenative.New(&ethpb.BeaconState{Slot: headSlot})
		require.NoError(t, err)

		currentSlot := headSlot
		mock := &chainMock.ChainService{State: headSt, Slot: &currentSlot}
		p := BeaconDbStater{ChainInfoFetcher: mock, GenesisTimeFetcher: mock}

		st, err := p.StateByEpoch(ctx, 0)
		require.NoError(t, err)
		// Should return head state since it's already past epoch start
		assert.Equal(t, headSlot, st.Slot())
	})

	t.Run("current epoch processes slots to epoch start", func(t *testing.T) {
		// Head is at slot 5 (epoch 0), requesting epoch 1
		// Current slot is 32 (epoch 1), so epoch 1 is current epoch
		headSlot := primitives.Slot(5)
		headSt, err := statenative.New(&ethpb.BeaconState{Slot: headSlot})
		require.NoError(t, err)

		currentSlot := slotsPerEpoch // slot 32, epoch 1
		mock := &chainMock.ChainService{State: headSt, Slot: &currentSlot}
		p := BeaconDbStater{ChainInfoFetcher: mock, GenesisTimeFetcher: mock}

		// Note: This will fail since ProcessSlotsUsingNextSlotCache requires proper setup
		// In real usage, the transition package handles this properly
		_, err = p.StateByEpoch(ctx, 1)
		// The error is expected since we don't have a fully initialized beacon state
		// that can process slots (missing committees, etc.)
		assert.NotNil(t, err)
	})

	t.Run("past epoch uses replay", func(t *testing.T) {
		// Head is at epoch 2, requesting epoch 0 (past)
		headSlot := slotsPerEpoch * 2 // slot 64, epoch 2
		headSt, err := statenative.New(&ethpb.BeaconState{Slot: headSlot})
		require.NoError(t, err)

		pastEpochSt, err := statenative.New(&ethpb.BeaconState{Slot: 0})
		require.NoError(t, err)

		currentSlot := headSlot
		mock := &chainMock.ChainService{State: headSt, Slot: &currentSlot}
		mockReplayer := mockstategen.NewReplayerBuilder()
		mockReplayer.SetMockStateForSlot(pastEpochSt, 0)
		p := BeaconDbStater{ChainInfoFetcher: mock, GenesisTimeFetcher: mock, ReplayerBuilder: mockReplayer}

		st, err := p.StateByEpoch(ctx, 0)
		require.NoError(t, err)
		assert.Equal(t, primitives.Slot(0), st.Slot())
	})

	t.Run("next epoch uses head state path", func(t *testing.T) {
		// Head is at slot 30 (epoch 0), requesting epoch 1 (next)
		// Current slot is 30 (epoch 0), so epoch 1 is next epoch
		headSlot := primitives.Slot(30)
		headSt, err := statenative.New(&ethpb.BeaconState{Slot: headSlot})
		require.NoError(t, err)

		currentSlot := headSlot
		mock := &chainMock.ChainService{State: headSt, Slot: &currentSlot}
		p := BeaconDbStater{ChainInfoFetcher: mock, GenesisTimeFetcher: mock}

		// Note: This will fail since ProcessSlotsUsingNextSlotCache requires proper setup
		_, err = p.StateByEpoch(ctx, 1)
		// The error is expected since we don't have a fully initialized beacon state
		assert.NotNil(t, err)
	})

	t.Run("head state already at target slot returns immediately", func(t *testing.T) {
		// Head is at slot 32 (epoch 1 start), requesting epoch 1
		headSlot := slotsPerEpoch // slot 32
		headSt, err := statenative.New(&ethpb.BeaconState{Slot: headSlot})
		require.NoError(t, err)

		currentSlot := headSlot
		mock := &chainMock.ChainService{State: headSt, Slot: &currentSlot}
		p := BeaconDbStater{ChainInfoFetcher: mock, GenesisTimeFetcher: mock}

		st, err := p.StateByEpoch(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, headSlot, st.Slot())
	})

	t.Run("head state past target slot returns head state", func(t *testing.T) {
		// Head is at slot 40, requesting epoch 1 (starts at slot 32)
		headSlot := primitives.Slot(40)
		headSt, err := statenative.New(&ethpb.BeaconState{Slot: headSlot})
		require.NoError(t, err)

		currentSlot := headSlot
		mock := &chainMock.ChainService{State: headSt, Slot: &currentSlot}
		p := BeaconDbStater{ChainInfoFetcher: mock, GenesisTimeFetcher: mock}

		st, err := p.StateByEpoch(ctx, 1)
		require.NoError(t, err)
		// Returns head state since it's already >= epoch start
		assert.Equal(t, headSlot, st.Slot())
	})
}

// TestStateRoot_MatchesServedState checks that StateRoot returns the root of the state that State serves for the same id.
// The canonical chain is genesis <- B31 <- B33 (head), so slot 32, the first slot of the checkpoint epoch 1, is empty.
// An orphaned block O33, built on genesis, shares slot 33 with B33.
func TestStateRoot_MatchesServedState(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = cfg.FarFutureEpoch
	params.OverrideBeaconConfig(cfg)

	ctx := t.Context()
	db := testDB.SetupDB(t)
	genesis, keys := util.DeterministicGenesisState(t, 64)
	genesisStateRoot, err := genesis.HashTreeRoot(ctx)
	require.NoError(t, err)
	genesisBlock := util.NewBeaconBlock()
	genesisBlock.Block.StateRoot = genesisStateRoot[:]
	genesisRoot, err := genesisBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	util.SaveBlock(t, ctx, db, genesisBlock)
	require.NoError(t, db.SaveGenesisBlockRoot(ctx, genesisRoot))
	require.NoError(t, db.SaveState(ctx, genesis.Copy(), genesisRoot))

	addBlock := func(pre state.BeaconState, slot primitives.Slot) ([32]byte, state.BeaconState) {
		b, err := util.GenerateFullBlock(pre.Copy(), keys, util.DefaultBlockGenConfig(), slot)
		require.NoError(t, err)
		wsb, err := blocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
		post, err := transition.ExecuteStateTransition(ctx, pre.Copy(), wsb)
		require.NoError(t, err)
		root, err := b.Block.HashTreeRoot()
		require.NoError(t, err)
		util.SaveBlock(t, ctx, db, b)
		require.NoError(t, db.SaveState(ctx, post.Copy(), root))
		return root, post
	}
	root31, st31 := addBlock(genesis, 31)
	root33, st33 := addBlock(st31, 33)
	addBlock(genesis, 33)

	cp := &ethpb.Checkpoint{Epoch: 1, Root: root31[:]}
	require.NoError(t, db.SaveFinalizedCheckpoint(ctx, cp))
	require.NoError(t, db.SaveJustifiedCheckpoint(ctx, cp))

	currentSlot := primitives.Slot(33)
	chain := &chainMock.ChainService{
		State:                      st33,
		Root:                       root33[:],
		Slot:                       &currentSlot,
		FinalizedCheckPoint:        cp,
		CurrentJustifiedCheckPoint: cp,
		CanonicalRoots:             map[[32]byte]bool{genesisRoot: true, root31: true, root33: true},
	}
	p := &BeaconDbStater{
		BeaconDB:           db,
		ChainInfoFetcher:   chain,
		GenesisTimeFetcher: chain,
		StateGenService:    stategen.New(db, doublylinkedtree.New()),
		ReplayerBuilder:    stategen.NewCanonicalHistory(db, chain, chain),
	}

	requireRootOfServedState := func(t *testing.T, stateId []byte, slot primitives.Slot) {
		st, err := p.State(ctx, stateId)
		require.NoError(t, err)
		require.Equal(t, slot, st.Slot())
		served, err := st.HashTreeRoot(ctx)
		require.NoError(t, err)
		root, err := p.StateRoot(ctx, stateId)
		require.NoError(t, err)
		assert.Equal(t, served, bytesutil.ToBytes32(root))
	}

	t.Run("empty slot", func(t *testing.T) {
		requireRootOfServedState(t, []byte("32"), 32)
	})
	t.Run("slot with an orphaned block", func(t *testing.T) {
		requireRootOfServedState(t, []byte("33"), 33)
	})
	t.Run("state root of an empty slot", func(t *testing.T) {
		requireRootOfServedState(t, st33.StateRoots()[32], 32)
	})
	t.Run("finalized with an empty epoch start slot", func(t *testing.T) {
		requireRootOfServedState(t, []byte("finalized"), 32)
	})
	t.Run("justified with an empty epoch start slot", func(t *testing.T) {
		requireRootOfServedState(t, []byte("justified"), 32)
	})
}
