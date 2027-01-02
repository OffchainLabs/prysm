package sync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution"
	doublylinkedtree "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/doubly-linked-tree"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	p2ptypes "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stategen"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/rand"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/ethereum/go-ethereum/p2p/enr"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	gcache "github.com/patrickmn/go-cache"
	logTest "github.com/sirupsen/logrus/hooks/test"
	"google.golang.org/protobuf/proto"
)

//	/- b1 - b2
//
// b0
//
//	\- b3
//
// Test b1 was missing then received and we can process b0 -> b1 -> b2
func TestRegularSyncBeaconBlockSubscriber_ProcessPendingBlocks1(t *testing.T) {
	db := dbtest.SetupDB(t)

	p1 := p2ptest.NewTestP2P(t)
	mockChain := &mock.ChainService{
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		},
	}
	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain:    mockChain,
			clock:    startup.NewClock(time.Unix(0, 0), [32]byte{}),
			stateGen: stategen.New(db, doublylinkedtree.New()),
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	b0 := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b0)
	b0Root, err := b0.Block.HashTreeRoot()
	require.NoError(t, err)

	// Setup head state for blockVerifyingState logic
	st, err := util.NewBeaconState()
	require.NoError(t, err)
	mockChain.Root = b0Root[:]
	mockChain.State = st
	b3 := util.NewBeaconBlock()
	b3.Block.Slot = 3
	b3.Block.ParentRoot = b0Root[:]
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b3)
	// Incomplete block link
	b1 := util.NewBeaconBlock()
	b1.Block.Slot = 1
	b1.Block.ParentRoot = b0Root[:]
	b1Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)
	b2 := util.NewBeaconBlock()
	b2.Block.Slot = 2
	b2.Block.ParentRoot = b1Root[:]
	b2Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)

	// Add b2 to the cache
	wsb, err := blocks.NewSignedBeaconBlock(b2)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b2.Block.Slot, wsb, b2Root))

	require.NoError(t, r.processPendingBlocks(t.Context()))
	assert.Equal(t, 1, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 1, len(r.seenPendingBlocks), "Incorrect size for seen pending block")

	// Add b1 to the cache
	wsb, err = blocks.NewSignedBeaconBlock(b1)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b1.Block.Slot, wsb, b1Root))
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b1)

	nBlock := util.NewBeaconBlock()
	nBlock.Block.Slot = b1.Block.Slot
	nRoot, err := nBlock.Block.HashTreeRoot()
	require.NoError(t, err)

	// Insert bad b1 in the cache to verify the good one doesn't get replaced.
	wsb, err = blocks.NewSignedBeaconBlock(nBlock)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(nBlock.Block.Slot, wsb, nRoot))
	require.NoError(t, r.processPendingBlocks(t.Context())) // Marks a block as bad
	require.NoError(t, r.processPendingBlocks(t.Context())) // Bad block removed on second run

	assert.Equal(t, 2, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 2, len(r.seenPendingBlocks), "Incorrect size for seen pending block")
}

func TestRegularSyncBeaconBlockSubscriber_OptimisticStatus(t *testing.T) {
	db := dbtest.SetupDB(t)

	p1 := p2ptest.NewTestP2P(t)
	mockChain := &mock.ChainService{
		Optimistic: true,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		},
	}
	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain:    mockChain,
			clock:    startup.NewClock(time.Unix(0, 0), [32]byte{}),
			stateGen: stategen.New(db, doublylinkedtree.New()),
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	b0 := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b0)
	b0Root, err := b0.Block.HashTreeRoot()
	require.NoError(t, err)

	// Setup head state for blockVerifyingState logic
	st, err := util.NewBeaconState()
	require.NoError(t, err)
	mockChain.Root = b0Root[:]
	mockChain.State = st
	b3 := util.NewBeaconBlock()
	b3.Block.Slot = 3
	b3.Block.ParentRoot = b0Root[:]
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b3)
	// Incomplete block link
	b1 := util.NewBeaconBlock()
	b1.Block.Slot = 1
	b1.Block.ParentRoot = b0Root[:]
	b1Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)
	b2 := util.NewBeaconBlock()
	b2.Block.Slot = 2
	b2.Block.ParentRoot = b1Root[:]
	b2Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)

	// Add b2 to the cache
	wsb, err := blocks.NewSignedBeaconBlock(b2)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b2.Block.Slot, wsb, b2Root))

	require.NoError(t, r.processPendingBlocks(t.Context()))
	assert.Equal(t, 1, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 1, len(r.seenPendingBlocks), "Incorrect size for seen pending block")

	// Add b1 to the cache
	wsb, err = blocks.NewSignedBeaconBlock(b1)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b1.Block.Slot, wsb, b1Root))
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b1)

	nBlock := util.NewBeaconBlock()
	nBlock.Block.Slot = b1.Block.Slot
	nRoot, err := nBlock.Block.HashTreeRoot()
	require.NoError(t, err)

	// Insert bad b1 in the cache to verify the good one doesn't get replaced.
	wsb, err = blocks.NewSignedBeaconBlock(nBlock)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(nBlock.Block.Slot, wsb, nRoot))
	require.NoError(t, r.processPendingBlocks(t.Context())) // Marks a block as bad
	require.NoError(t, r.processPendingBlocks(t.Context())) // Bad block removed on second run

	assert.Equal(t, 2, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 2, len(r.seenPendingBlocks), "Incorrect size for seen pending block")
}

func TestRegularSyncBeaconBlockSubscriber_ExecutionEngineTimesOut(t *testing.T) {
	db := dbtest.SetupDB(t)

	p1 := p2ptest.NewTestP2P(t)
	fcs := doublylinkedtree.New()
	mockChain := &mock.ChainService{
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		},
		ReceiveBlockMockErr: execution.ErrHTTPTimeout,
	}
	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain:    mockChain,
			clock:    startup.NewClock(time.Unix(0, 0), [32]byte{}),
			stateGen: stategen.New(db, fcs),
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	b0 := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b0)
	b0Root, err := b0.Block.HashTreeRoot()
	require.NoError(t, err)

	// Setup head state for blockVerifyingState logic
	st, err := util.NewBeaconState()
	require.NoError(t, err)
	mockChain.Root = b0Root[:]
	mockChain.State = st
	b3 := util.NewBeaconBlock()
	b3.Block.Slot = 3
	b3.Block.ParentRoot = b0Root[:]
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b3)
	// Incomplete block link
	b1 := util.NewBeaconBlock()
	b1.Block.Slot = 1
	b1.Block.ParentRoot = b0Root[:]
	b1Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)
	b2 := util.NewBeaconBlock()
	b2.Block.Slot = 2
	b2.Block.ParentRoot = b1Root[:]
	b2Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)

	// Add b2 to the cache
	wsb, err := blocks.NewSignedBeaconBlock(b2)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b2.Block.Slot, wsb, b2Root))

	require.NoError(t, r.processPendingBlocks(t.Context()))
	assert.Equal(t, 1, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 1, len(r.seenPendingBlocks), "Incorrect size for seen pending block")

	// Add b1 to the cache
	wsb, err = blocks.NewSignedBeaconBlock(b1)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b1.Block.Slot, wsb, b1Root))
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b1)

	nBlock := util.NewBeaconBlock()
	nBlock.Block.Slot = b1.Block.Slot
	nRoot, err := nBlock.Block.HashTreeRoot()
	require.NoError(t, err)

	// Insert bad b1 in the cache to verify the good one doesn't get replaced.
	wsb, err = blocks.NewSignedBeaconBlock(nBlock)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(nBlock.Block.Slot, wsb, nRoot))
	require.NoError(t, r.processPendingBlocks(t.Context())) // Marks a block as bad
	require.NoError(t, r.processPendingBlocks(t.Context())) // Bad block removed on second run

	assert.Equal(t, 2, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 2, len(r.seenPendingBlocks), "Incorrect size for seen pending block")
	require.Equal(t, 0, len(r.badBlockCache.Keys())) // Account for the bad block above
	require.Equal(t, 0, len(r.seenBlockCache.Keys()))
}

func TestRegularSync_InsertDuplicateBlocks(t *testing.T) {
	db := dbtest.SetupDB(t)

	p1 := p2ptest.NewTestP2P(t)
	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain: &mock.ChainService{
				FinalizedCheckPoint: &ethpb.Checkpoint{
					Epoch: 0,
					Root:  make([]byte, 32),
				},
			},
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	b0 := util.NewBeaconBlock()
	b0r := [32]byte{'a'}
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b0)
	b0Root, err := b0.Block.HashTreeRoot()
	require.NoError(t, err)
	b1 := util.NewBeaconBlock()
	b1.Block.Slot = 1
	b1.Block.ParentRoot = b0Root[:]
	b1r := [32]byte{'b'}

	wsb, err := blocks.NewSignedBeaconBlock(b0)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b0.Block.Slot, wsb, b0r))
	require.Equal(t, 1, len(r.pendingBlocksInCache(b0.Block.Slot)), "Block was not added to map")

	wsb, err = blocks.NewSignedBeaconBlock(b1)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b1.Block.Slot, wsb, b1r))
	require.Equal(t, 1, len(r.pendingBlocksInCache(b1.Block.Slot)), "Block was not added to map")

	// Add duplicate block which should not be saved.
	wsb, err = blocks.NewSignedBeaconBlock(b0)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b0.Block.Slot, wsb, b0r))
	require.Equal(t, 1, len(r.pendingBlocksInCache(b0.Block.Slot)), "Block was added to map")

	// Add duplicate block which should not be saved.
	wsb, err = blocks.NewSignedBeaconBlock(b1)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b1.Block.Slot, wsb, b1r))
	require.Equal(t, 1, len(r.pendingBlocksInCache(b1.Block.Slot)), "Block was added to map")

}

func TestRegularSyncBeaconBlockSubscriber_DoNotReprocessBlock(t *testing.T) {
	db := dbtest.SetupDB(t)

	p1 := p2ptest.NewTestP2P(t)
	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain: &mock.ChainService{
				FinalizedCheckPoint: &ethpb.Checkpoint{
					Epoch: 0,
				},
			},
			clock:    startup.NewClock(time.Unix(0, 0), [32]byte{}),
			stateGen: stategen.New(db, doublylinkedtree.New()),
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	b0 := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b0)
	b0Root, err := b0.Block.HashTreeRoot()
	require.NoError(t, err)
	b3 := util.NewBeaconBlock()
	b3.Block.Slot = 3
	b3.Block.ParentRoot = b0Root[:]
	b3Root, err := b3.Block.HashTreeRoot()
	require.NoError(t, err)

	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b3)

	// Add b3 to the cache
	wsb, err := blocks.NewSignedBeaconBlock(b3)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b3.Block.Slot, wsb, b3Root))

	require.NoError(t, r.processPendingBlocks(t.Context()))
	assert.Equal(t, 0, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 0, len(r.seenPendingBlocks), "Incorrect size for seen pending block")
}

//	/- b1 - b2 - b5
//
// b0
//
//	\- b3 - b4
//
// Test b2 and b3 were missed, after receiving them we can process 2 chains.
func TestRegularSyncBeaconBlockSubscriber_ProcessPendingBlocks_2Chains(t *testing.T) {
	db := dbtest.SetupDB(t)
	p1 := p2ptest.NewTestP2P(t)
	p2 := p2ptest.NewTestP2P(t)
	p1.Connect(p2)
	assert.Equal(t, 1, len(p1.BHost.Network().Peers()), "Expected peers to be connected")
	pcl := protocol.ID("/eth2/beacon_chain/req/hello/1/ssz_snappy")
	var wg sync.WaitGroup
	wg.Add(1)
	p2.BHost.SetStreamHandler(pcl, func(stream network.Stream) {
		defer wg.Done()
		code, errMsg, err := ReadStatusCode(stream, p1.Encoding())
		assert.NoError(t, err)
		if code == 0 {
			t.Error("Expected a non-zero code")
		}
		if errMsg != p2ptypes.ErrWrongForkDigestVersion.Error() {
			t.Logf("Received error string len %d, wanted error string len %d", len(errMsg), len(p2ptypes.ErrWrongForkDigestVersion.Error()))
			t.Errorf("Received unexpected message response in the stream: %s. Wanted %s.", errMsg, p2ptypes.ErrWrongForkDigestVersion.Error())
		}
	})

	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain: &mock.ChainService{
				FinalizedCheckPoint: &ethpb.Checkpoint{
					Epoch: 0,
					Root:  make([]byte, 32),
				},
			},
			clock:    startup.NewClock(time.Unix(0, 0), [32]byte{}),
			stateGen: stategen.New(db, doublylinkedtree.New()),
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	p1.Peers().Add(new(enr.Record), p2.PeerID(), nil, network.DirOutbound)
	p1.Peers().SetConnectionState(p2.PeerID(), peers.Connected)
	p1.Peers().SetChainState(p2.PeerID(), &ethpb.StatusV2{})

	b0 := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b0)
	b0Root, err := b0.Block.HashTreeRoot()
	require.NoError(t, err)

	// Setup head state for blockVerifyingState logic
	st, err := util.NewBeaconState()
	require.NoError(t, err)
	mockChain := r.cfg.chain.(*mock.ChainService)
	mockChain.Root = b0Root[:]
	mockChain.State = st

	b1 := util.NewBeaconBlock()
	b1.Block.Slot = 1
	b1.Block.ParentRoot = b0Root[:]
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b1)
	b1Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)

	// Incomplete block links
	b2 := util.NewBeaconBlock()
	b2.Block.Slot = 2
	b2.Block.ParentRoot = b1Root[:]
	b2Root, err := b2.Block.HashTreeRoot()
	require.NoError(t, err)
	b5 := util.NewBeaconBlock()
	b5.Block.Slot = 5
	b5.Block.ParentRoot = b2Root[:]
	b5Root, err := b5.Block.HashTreeRoot()
	require.NoError(t, err)
	b3 := util.NewBeaconBlock()
	b3.Block.Slot = 3
	b3.Block.ParentRoot = b0Root[:]
	b3Root, err := b3.Block.HashTreeRoot()
	require.NoError(t, err)
	b4 := util.NewBeaconBlock()
	b4.Block.Slot = 4
	b4.Block.ParentRoot = b3Root[:]
	b4Root, err := b4.Block.HashTreeRoot()
	require.NoError(t, err)

	wsb, err := blocks.NewSignedBeaconBlock(b4)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b4.Block.Slot, wsb, b4Root))
	wsb, err = blocks.NewSignedBeaconBlock(b5)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b5.Block.Slot, wsb, b5Root))

	require.NoError(t, r.processPendingBlocks(t.Context())) // Marks a block as bad
	require.NoError(t, r.processPendingBlocks(t.Context())) // Bad block removed on second run

	assert.Equal(t, 2, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 2, len(r.seenPendingBlocks), "Incorrect size for seen pending block")

	// Add b3 to the cache
	wsb, err = blocks.NewSignedBeaconBlock(b3)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b3.Block.Slot, wsb, b3Root))
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b3)

	require.NoError(t, r.processPendingBlocks(t.Context())) // Marks a block as bad
	require.NoError(t, r.processPendingBlocks(t.Context())) // Bad block removed on second run

	assert.Equal(t, 2, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 2, len(r.seenPendingBlocks), "Incorrect size for seen pending block")

	// Add b2 to the cache
	wsb, err = blocks.NewSignedBeaconBlock(b2)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b2.Block.Slot, wsb, b2Root))

	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b2)

	require.NoError(t, r.processPendingBlocks(t.Context())) // Marks a block as bad
	require.NoError(t, r.processPendingBlocks(t.Context())) // Bad block removed on second run

	assert.Equal(t, 2, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 2, len(r.seenPendingBlocks), "Incorrect size for seen pending block")
}

func TestRegularSyncBeaconBlockSubscriber_PruneOldPendingBlocks(t *testing.T) {
	db := dbtest.SetupDB(t)
	p1 := p2ptest.NewTestP2P(t)
	p2 := p2ptest.NewTestP2P(t)
	p1.Connect(p2)
	assert.Equal(t, 1, len(p1.BHost.Network().Peers()), "Expected peers to be connected")

	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain: &mock.ChainService{
				FinalizedCheckPoint: &ethpb.Checkpoint{
					Epoch: 1,
					Root:  make([]byte, 32),
				},
			},
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	p1.Peers().Add(new(enr.Record), p1.PeerID(), nil, network.DirOutbound)
	p1.Peers().SetConnectionState(p1.PeerID(), peers.Connected)
	p1.Peers().SetChainState(p1.PeerID(), &ethpb.StatusV2{})

	b0 := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b0)
	b0Root, err := b0.Block.HashTreeRoot()
	require.NoError(t, err)
	b1 := util.NewBeaconBlock()
	b1.Block.Slot = 1
	b1.Block.ParentRoot = b0Root[:]
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b1)
	b1Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)

	// Incomplete block links
	b2 := util.NewBeaconBlock()
	b2.Block.Slot = 2
	b2.Block.ParentRoot = b1Root[:]
	b2Root, err := b2.Block.HashTreeRoot()
	require.NoError(t, err)
	b5 := util.NewBeaconBlock()
	b5.Block.Slot = 5
	b5.Block.ParentRoot = b2Root[:]
	b5Root, err := b5.Block.HashTreeRoot()
	require.NoError(t, err)
	b3 := util.NewBeaconBlock()
	b3.Block.Slot = 3
	b3.Block.ParentRoot = b0Root[:]
	b3Root, err := b3.Block.HashTreeRoot()
	require.NoError(t, err)
	b4 := util.NewBeaconBlock()
	b4.Block.Slot = 4
	b4.Block.ParentRoot = b3Root[:]
	b4Root, err := b4.Block.HashTreeRoot()
	require.NoError(t, err)

	wsb, err := blocks.NewSignedBeaconBlock(b2)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b2.Block.Slot, wsb, b2Root))
	wsb, err = blocks.NewSignedBeaconBlock(b3)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b3.Block.Slot, wsb, b3Root))
	wsb, err = blocks.NewSignedBeaconBlock(b4)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b4.Block.Slot, wsb, b4Root))
	wsb, err = blocks.NewSignedBeaconBlock(b5)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b5.Block.Slot, wsb, b5Root))

	require.NoError(t, r.processPendingBlocks(t.Context()))
	assert.Equal(t, 0, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 0, len(r.seenPendingBlocks), "Incorrect size for seen pending block")
}

func TestService_sortedPendingSlots(t *testing.T) {
	r := &Service{
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}

	var lastSlot primitives.Slot = math.MaxUint64
	wsb, err := blocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlock(&ethpb.SignedBeaconBlock{Block: &ethpb.BeaconBlock{Slot: lastSlot}}))
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(lastSlot, wsb, [32]byte{1}))
	wsb, err = blocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlock(&ethpb.SignedBeaconBlock{Block: &ethpb.BeaconBlock{Slot: lastSlot - 3}}))
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(lastSlot-3, wsb, [32]byte{2}))
	wsb, err = blocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlock(&ethpb.SignedBeaconBlock{Block: &ethpb.BeaconBlock{Slot: lastSlot - 5}}))
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(lastSlot-5, wsb, [32]byte{3}))
	wsb, err = blocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlock(&ethpb.SignedBeaconBlock{Block: &ethpb.BeaconBlock{Slot: lastSlot - 2}}))
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(lastSlot-2, wsb, [32]byte{4}))

	want := []primitives.Slot{lastSlot - 5, lastSlot - 3, lastSlot - 2, lastSlot}
	assert.DeepEqual(t, want, r.sortedPendingSlots(), "Unexpected pending slots list")
}

func TestService_BatchRootRequest(t *testing.T) {
	db := dbtest.SetupDB(t)
	p1 := p2ptest.NewTestP2P(t)
	p2 := p2ptest.NewTestP2P(t)
	p1.Connect(p2)
	assert.Equal(t, 1, len(p1.BHost.Network().Peers()), "Expected peers to be connected")

	st, keys := util.DeterministicGenesisState(t, 64)
	chain := &mock.ChainService{
		State: st,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 1,
			Root:  make([]byte, 32),
		},
		ValidatorsRoot: [32]byte{},
		Genesis:        time.Now().Add(-10 * params.BeaconConfig().SlotDuration()), // The requested blocks must not be from the future.
	}
	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain:    chain,
			clock:    startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	p1.Peers().Add(new(enr.Record), p2.PeerID(), nil, network.DirOutbound)
	p1.Peers().SetConnectionState(p2.PeerID(), peers.Connected)
	p1.Peers().SetChainState(p2.PeerID(), &ethpb.StatusV2{FinalizedEpoch: 2})

	b0 := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b0)
	b0Root, err := b0.Block.HashTreeRoot()
	require.NoError(t, err)
	b1 := util.NewBeaconBlock()
	b1.Block.Slot = 1
	b1.Block.ParentRoot = b0Root[:]
	util.SaveBlock(t, t.Context(), r.cfg.beaconDB, b1)
	b1Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)

	b2 := util.NewBeaconBlock()
	b2.Block.Slot = 2
	b2.Block.ParentRoot = b1Root[:]
	b2Root, err := b2.Block.HashTreeRoot()
	require.NoError(t, err)
	b5 := util.NewBeaconBlock()
	b5.Block.Slot = 5
	b5.Block.ParentRoot = b2Root[:]
	b5Root, err := b5.Block.HashTreeRoot()
	require.NoError(t, err)
	b3 := util.NewBeaconBlock()
	b3.Block.Slot = 3
	b3.Block.ParentRoot = b0Root[:]
	b3Root, err := b3.Block.HashTreeRoot()
	require.NoError(t, err)
	b4 := util.NewBeaconBlock()
	b4.Block.Slot = 4
	b4.Block.ParentRoot = b3Root[:]
	b4Root, err := b4.Block.HashTreeRoot()
	require.NoError(t, err)

	for _, blk := range []*ethpb.SignedBeaconBlock{b2, b3, b4, b5} {
		blk.Signature, err = signing.ComputeDomainAndSign(st, 0, blk.Block, params.BeaconConfig().DomainBeaconProposer, keys[0])
		require.NoError(t, err)
	}

	// Send in duplicated roots to also test deduplication.
	sentRoots := p2ptypes.BeaconBlockByRootsReq{b2Root, b2Root, b3Root, b3Root, b4Root, b5Root}
	expectedRoots := p2ptypes.BeaconBlockByRootsReq{b2Root, b3Root, b4Root, b5Root}

	pcl := protocol.ID("/eth2/beacon_chain/req/beacon_blocks_by_root/1/ssz_snappy")
	var wg sync.WaitGroup
	wg.Add(1)
	p2.BHost.SetStreamHandler(pcl, func(stream network.Stream) {
		defer wg.Done()
		var out p2ptypes.BeaconBlockByRootsReq
		assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, &out))
		assert.DeepEqual(t, expectedRoots, out, "Did not receive expected message")
		response := []*ethpb.SignedBeaconBlock{b2, b3, b4, b5}
		for _, blk := range response {
			_, err := stream.Write([]byte{responseCodeSuccess})
			assert.NoError(t, err, "Could not write to stream")
			_, err = p2.Encoding().EncodeWithMaxLength(stream, blk)
			assert.NoError(t, err, "Could not send response back")
		}
		assert.NoError(t, stream.Close())
	})

	require.NoError(t, r.sendBatchRootRequest(t.Context(), sentRoots, nil, rand.NewGenerator()))

	if util.WaitTimeout(&wg, 1*time.Second) {
		t.Fatal("Did not receive stream within 1 sec")
	}
	assert.Equal(t, 4, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
	assert.Equal(t, 4, len(r.seenPendingBlocks), "Incorrect size for seen pending block")
}

func TestService_AddPendingBlockToQueueOverMax(t *testing.T) {
	r := &Service{
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}

	b := util.NewBeaconBlock()
	b1 := b.Copy()
	b1.Block.StateRoot = []byte{'a'}
	b2 := b.Copy()
	b2.Block.StateRoot = []byte{'b'}
	wsb, err := blocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(0, wsb, [32]byte{}))
	wsb, err = blocks.NewSignedBeaconBlock(b1)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(0, wsb, [32]byte{1}))
	wsb, err = blocks.NewSignedBeaconBlock(b2)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(0, wsb, [32]byte{2}))

	b3 := b.Copy()
	b3.Block.StateRoot = []byte{'c'}
	wsb, err = blocks.NewSignedBeaconBlock(b2)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(0, wsb, [32]byte{3}))
	require.Equal(t, maxBlocksPerSlot, len(r.pendingBlocksInCache(0)))
}

func TestService_ProcessPendingBlockOnCorrectSlot(t *testing.T) {
	ctx := t.Context()
	db := dbtest.SetupDB(t)

	p1 := p2ptest.NewTestP2P(t)
	fcs := doublylinkedtree.New()
	mockChain := mock.ChainService{
		Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		}}
	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain:    &mockChain,
			clock:    startup.NewClock(mockChain.Genesis, mockChain.ValidatorsRoot),
			stateGen: stategen.New(db, fcs),
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)

	mockChain.Root = bRoot[:]
	mockChain.State = beaconState

	b1 := util.NewBeaconBlock()
	b1.Block.ParentRoot = bRoot[:]
	b1.Block.Slot = 1
	b1Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)
	b1.Block.ProposerIndex = proposerIdx
	b1.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, b1.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	b2 := util.NewBeaconBlock()
	b2.Block.Slot = 2
	b2.Block.ParentRoot = bRoot[:]
	b2Root, err := b2.Block.HashTreeRoot()
	require.NoError(t, err)

	b3 := util.NewBeaconBlock()
	b3.Block.Slot = 3
	b3.Block.ParentRoot = b2Root[:]
	b3Root, err := b3.Block.HashTreeRoot()
	require.NoError(t, err)

	// Add block1 for slot1
	wsb, err := blocks.NewSignedBeaconBlock(b1)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b1.Block.Slot, wsb, b1Root))
	// Add block2 for slot2
	wsb, err = blocks.NewSignedBeaconBlock(b2)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b2.Block.Slot, wsb, b2Root))
	// Add block3 for slot3
	wsb, err = blocks.NewSignedBeaconBlock(b3)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b3.Block.Slot, wsb, b3Root))

	// processPendingBlocks should process only blocks of the current slot. i.e. slot 1.
	// Then check if the other two blocks are still in the pendingQueue.
	require.NoError(t, r.processPendingBlocks(t.Context()))
	assert.Equal(t, 2, len(r.slotToPendingBlocks.Items()), "Incorrect size for slot to pending blocks cache")
}

func TestService_ProcessBadPendingBlocks(t *testing.T) {
	ctx := t.Context()
	db := dbtest.SetupDB(t)

	p1 := p2ptest.NewTestP2P(t)
	mockChain := mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		}}
	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain:    &mockChain,
			stateGen: stategen.New(db, doublylinkedtree.New()),
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)

	mockChain.Root = bRoot[:]
	mockChain.State = beaconState

	b1 := util.NewBeaconBlock()
	b1.Block.ParentRoot = bRoot[:]
	b1.Block.Slot = 1
	b1Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)
	b1.Block.ProposerIndex = proposerIdx
	b1.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, b1.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	b := util.NewBeaconBlock()
	b.Block.Slot = 55
	b.Block.ParentRoot = []byte{'A', 'B', 'C'}
	bA, err := blocks.NewSignedBeaconBlock(b)
	assert.NoError(t, err)

	// Add block1 for slot 55
	require.NoError(t, r.insertBlockToPendingQueue(b.Block.Slot, bA, b1Root))
	bB, err := blocks.NewSignedBeaconBlock(util.NewBeaconBlock())
	assert.NoError(t, err)
	// remove with a different block from the same slot.
	require.NoError(t, r.deleteBlockFromPendingQueue(b.Block.Slot, bB, b1Root))
}

func TestAlreadySyncingBlock(t *testing.T) {
	ctx := t.Context()
	db := dbtest.SetupDB(t)
	hook := logTest.NewGlobal()

	mockChain := &mock.ChainService{
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		},
	}

	p1 := p2ptest.NewTestP2P(t)
	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain:    mockChain,
			clock:    startup.NewClock(time.Unix(0, 0), [32]byte{}),
			stateGen: stategen.New(db, doublylinkedtree.New()),
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	b := util.NewBeaconBlock()
	b.Block.Slot = 2
	bRoot, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	wsb, err := blocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b.Block.Slot, wsb, bRoot))
	mockChain.SyncingRoot = bRoot
	require.NoError(t, r.processPendingBlocks(ctx))
	require.LogsContain(t, hook, "Skipping pending block already being processed")
}

func TestExpirationCache_PruneOldBlocksCorrectly(t *testing.T) {
	ctx := t.Context()
	db := dbtest.SetupDB(t)

	mockChain := &mock.ChainService{
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		},
	}

	p1 := p2ptest.NewTestP2P(t)
	// Reset expiration time
	currExpTime := pendingBlockExpTime
	defer func() {
		pendingBlockExpTime = currExpTime
	}()
	pendingBlockExpTime = 500 * time.Millisecond

	r := NewService(ctx,
		WithStateGen(stategen.New(db, doublylinkedtree.New())),
		WithDatabase(db),
		WithChainService(mockChain),
		WithP2P(p1),
	)
	b1 := util.NewBeaconBlock()
	b1.Block.Slot = 1
	b1.Block.ProposerIndex = 10
	b1Root, err := b1.Block.HashTreeRoot()
	require.NoError(t, err)
	wsb, err := blocks.NewSignedBeaconBlock(b1)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(1, wsb, b1Root))

	// Add new block with the same slot.
	b2 := util.NewBeaconBlock()
	b2.Block.Slot = 1
	b2.Block.ProposerIndex = 11
	b2Root, err := b2.Block.HashTreeRoot()
	require.NoError(t, err)
	wsb, err = blocks.NewSignedBeaconBlock(b2)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(1, wsb, b2Root))

	require.Equal(t, true, r.hasPendingBlock(b1Root))
	require.Equal(t, true, r.hasPendingBlock(b2Root))
	require.Equal(t, 2, len(r.pendingBlocksInCache(1)))

	// Wait for expiration cache to cleanup and remove old block.
	time.Sleep(2 * pendingBlockExpTime)

	// Run pending queue with expired blocks.
	require.NoError(t, r.processPendingBlocks(ctx))

	assert.Equal(t, false, r.hasPendingBlock(b1Root))
	assert.Equal(t, false, r.hasPendingBlock(b2Root))
	assert.Equal(t, 0, len(r.pendingBlocksInCache(1)))
}

// Override only the transport so requests still exercise the shared fetch and RPC paths.
type parentRequestP2P struct {
	p2p.P2P
	send func(context.Context, any) (network.Stream, error)
}

func (p *parentRequestP2P) Send(ctx context.Context, msg any, _ string, _ peer.ID) (network.Stream, error) {
	return p.send(ctx, msg)
}

type stalledParentStream struct {
	network.Stream
	reading chan struct{}
	reset   chan struct{}
	started sync.Once
	once    sync.Once
}

func (s *stalledParentStream) Read([]byte) (int, error) {
	s.started.Do(func() { close(s.reading) })
	<-s.reset
	return 0, network.ErrReset
}

func (s *stalledParentStream) Reset() error {
	s.once.Do(func() { close(s.reset) })
	return nil
}

func (*stalledParentStream) Close() error                    { return nil }
func (*stalledParentStream) SetReadDeadline(time.Time) error { return nil }

func parentRequestService(t *testing.T, send func(context.Context, any) (network.Stream, error)) *Service {
	t.Helper()
	p := &parentRequestP2P{P2P: p2ptest.NewTestP2P(t), send: send}
	pid := peer.ID("parent-peer")
	p.Peers().Add(new(enr.Record), pid, nil, network.DirOutbound)
	p.Peers().SetConnectionState(pid, peers.Connected)
	p.Peers().SetChainState(pid, &ethpb.StatusV2{FinalizedEpoch: 1})
	s := NewService(t.Context(), WithP2P(p), WithDatabase(dbtest.SetupDB(t)),
		WithChainService(&mock.ChainService{FinalizedCheckPoint: &ethpb.Checkpoint{}}))
	t.Cleanup(s.cancel)
	s.cfg.clock = startup.NewClock(time.Now(), [32]byte{})
	s.cfg.initialSync = &mockSync.Sync{}
	return s
}

func TestValidateSidecar_ParentRequestServiceLifetime(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	params.BeaconConfig().FuluForkEpoch = 0
	params.BeaconConfig().GloasForkEpoch = 1
	params.BeaconConfig().InitializeForkSchedule()

	requests := make(chan context.Context, numOfTries)
	stream := &stalledParentStream{reading: make(chan struct{}), reset: make(chan struct{})}
	t.Cleanup(func() { _ = stream.Reset() })
	s := parentRequestService(t, func(ctx context.Context, _ any) (network.Stream, error) {
		requests <- ctx
		return stream, nil
	})
	missingParent := errors.New("missing parent")
	s.newBlobVerifier = func(blocks.ROBlob, []verification.Requirement) verification.BlobVerifier {
		return &verification.MockBlobVerifier{ErrSidecarParentSeen: missingParent}
	}
	_, blobs := util.GenerateTestDenebBlockWithSidecar(t, [32]byte{1}, 1, 1)
	buf := new(bytes.Buffer)
	_, err := s.cfg.p2p.Encoding().EncodeGossip(buf, blobs[0].BlobSidecar)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.BlobSidecar]()]
	topic = s.addDigestAndIndexToTopic(topic, s.currentForkDigest(), 0) + s.cfg.p2p.Encoding().ProtocolSuffix()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result, err := s.validateBlob(ctx, peer.ID("parent-peer"), &pubsub.Message{Message: &pb.Message{Data: buf.Bytes(), Topic: &topic}})
	cancel()
	require.Equal(t, pubsub.ValidationIgnore, result)
	require.ErrorIs(t, err, missingParent)

	select {
	case <-stream.reading:
	case <-time.After(time.Second):
		t.Fatal("parent request did not reach response read after validation returned")
	}
	requestCtx := <-requests
	require.NoError(t, requestCtx.Err(), "validation cancellation must not cancel parent fetch")

	// Ensure the request context has a bounded deadline.
	_, bounded := requestCtx.Deadline()
	require.Equal(t, true, bounded)

	// Stop the service and ensure the parent request is canceled.
	require.NoError(t, s.Stop())
	require.ErrorIs(t, requestCtx.Err(), context.Canceled)
	select {
	case <-stream.reset:
	case <-time.After(time.Second):
		t.Fatal("service stop did not interrupt the parent response read")
	}
}

func TestService_BatchRootRequestCancellation(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	params.BeaconConfig().GloasForkEpoch = 0
	params.BeaconConfig().InitializeForkSchedule()

	t.Run("block and envelope reads", func(t *testing.T) {
		streams := make(chan *stalledParentStream, 2*numOfTries)
		s := parentRequestService(t, func(ctx context.Context, _ any) (network.Stream, error) {
			_, bounded := ctx.Deadline()
			assert.Equal(t, true, bounded)
			stream := &stalledParentStream{reading: make(chan struct{}), reset: make(chan struct{})}
			t.Cleanup(func() { _ = stream.Reset() })
			streams <- stream
			return stream, nil
		})
		done := make(chan error, 1)
		go func() { done <- s.sendBatchRootRequest(s.ctx, [][32]byte{{1}}, nil, rand.NewGenerator()) }()
		for range 2 {
			select {
			case stream := <-streams:
				select {
				case <-stream.reading:
				case <-time.After(time.Second):
					t.Fatal("request did not reach response read")
				}
			case <-time.After(time.Second):
				t.Fatal("block and envelope requests did not both start")
			}
		}
		require.NoError(t, s.Stop())
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(time.Second):
			t.Fatal("canceled batch did not return promptly")
		}
		require.Equal(t, 0, len(streams), "canceled requests must not be retried")
	})

	t.Run("envelope timeouts preserve retries", func(t *testing.T) {
		previousTimeout := respTimeout
		respTimeout = 20 * time.Millisecond
		t.Cleanup(func() { respTimeout = previousTimeout })

		blockAttempts, envelopeAttempts := 0, 0
		s := parentRequestService(t, func(ctx context.Context, msg any) (network.Stream, error) {
			if _, ok := msg.(*p2ptypes.ExecutionPayloadEnvelopesByRootReq); ok {
				envelopeAttempts++
				<-ctx.Done()
				assert.Equal(t, context.DeadlineExceeded, ctx.Err())
				return nil, ctx.Err()
			}
			blockAttempts++
			return nil, errors.New("request failed")
		})

		require.NoError(t, s.sendBatchRootRequest(s.ctx, [][32]byte{{1}}, nil, rand.NewGenerator()))
		require.NoError(t, s.ctx.Err())
		require.Equal(t, numOfTries, blockAttempts)
		require.Equal(t, numOfTries, envelopeAttempts)
	})

	params.BeaconConfig().GloasForkEpoch = 1
	for _, cancelAt := range []int{0, 1, numOfTries, numOfTries + 1} {
		t.Run(fmt.Sprintf("cancel at attempt %d", cancelAt), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			attempts := 0
			s := parentRequestService(t, func(context.Context, any) (network.Stream, error) {
				attempts++
				if attempts == cancelAt {
					cancel()
				}
				return nil, errors.New("request failed")
			})
			if cancelAt == 0 {
				cancel()
			}
			err := s.sendBatchRootRequest(ctx, [][32]byte{{1}}, nil, rand.NewGenerator())
			if cancelAt <= numOfTries {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, min(cancelAt, numOfTries), attempts)
		})
	}
}

type blockBroadcastRecorder struct {
	p2p.P2P
	current primitives.Epoch
	epochs  []primitives.Epoch
}

func (p *blockBroadcastRecorder) Broadcast(context.Context, proto.Message) error {
	p.epochs = append(p.epochs, p.current)
	return nil
}

func (p *blockBroadcastRecorder) BroadcastForEpoch(_ context.Context, _ proto.Message, epoch primitives.Epoch) error {
	p.epochs = append(p.epochs, epoch)
	return nil
}

func TestService_ProcessPendingBlocks_BroadcastsOnBlockForkDigest(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.AltairForkEpoch = 1
	params.OverrideBeaconConfig(cfg)

	ctx := t.Context()
	db := dbtest.SetupDB(t)
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parent := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parent)
	parentRoot, err := parent.Block.HashTreeRoot()
	require.NoError(t, err)

	// The node is at the first Altair slot, so the current digest differs from the block's.
	clock := startup.NewClock(time.Now(), [32]byte{}, startup.WithSlotAsNow(params.BeaconConfig().SlotsPerEpoch))
	require.NotEqual(t, params.ForkDigest(0), params.ForkDigest(clock.CurrentEpoch()))
	p := &blockBroadcastRecorder{P2P: p2ptest.NewTestP2P(t), current: clock.CurrentEpoch()}
	r := &Service{
		cfg: &config{
			p2p:      p,
			beaconDB: db,
			chain:    &mock.ChainService{Root: parentRoot[:], State: beaconState, FinalizedCheckPoint: &ethpb.Checkpoint{}},
			clock:    clock,
			stateGen: stategen.New(db, doublylinkedtree.New()),
		},
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	r.initCaches()

	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)
	b := util.NewBeaconBlock()
	b.Block.Slot = 1
	b.Block.ParentRoot = parentRoot[:]
	b.Block.ProposerIndex = proposerIdx
	b.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, b.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)
	root, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	wsb, err := blocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	require.NoError(t, r.insertBlockToPendingQueue(b.Block.Slot, wsb, root))

	require.NoError(t, r.processPendingBlocks(ctx))
	require.Equal(t, 0, len(r.slotToPendingBlocks.Items()), "pending block was not processed")
	require.DeepEqual(t, []primitives.Epoch{0}, p.epochs, "block must be broadcast on its own fork digest, not the current one")
}

func TestService_ReceiveAndBroadCastBlock_SkipsSeenProposerSlot(t *testing.T) {
	tests := []struct {
		name          string
		seenBefore    bool
		wantBroadcast int
	}{
		{name: "first block of the proposer and slot is broadcast", seenBefore: false, wantBroadcast: 1},
		{name: "conflicting block of the proposer and slot is not broadcast", seenBefore: true, wantBroadcast: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			db := dbtest.SetupDB(t)
			beaconState, privKeys := util.DeterministicGenesisState(t, 100)
			parent := util.NewBeaconBlock()
			util.SaveBlock(t, ctx, db, parent)
			parentRoot, err := parent.Block.HashTreeRoot()
			require.NoError(t, err)

			clock := startup.NewClock(time.Now(), [32]byte{})
			p := &blockBroadcastRecorder{P2P: p2ptest.NewTestP2P(t), current: clock.CurrentEpoch()}
			r := &Service{
				cfg: &config{
					p2p:      p,
					beaconDB: db,
					chain:    &mock.ChainService{Root: parentRoot[:], State: beaconState, FinalizedCheckPoint: &ethpb.Checkpoint{}},
					clock:    clock,
					stateGen: stategen.New(db, doublylinkedtree.New()),
				},
				slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
				seenPendingBlocks:   make(map[[32]byte]parentLink),
			}
			r.initCaches()

			copied := beaconState.Copy()
			require.NoError(t, copied.SetSlot(1))
			proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
			require.NoError(t, err)
			b := util.NewBeaconBlock()
			b.Block.Slot = 1
			b.Block.ParentRoot = parentRoot[:]
			b.Block.ProposerIndex = proposerIdx
			b.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, b.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
			require.NoError(t, err)
			root, err := b.Block.HashTreeRoot()
			require.NoError(t, err)
			wsb, err := blocks.NewSignedBeaconBlock(b)
			require.NoError(t, err)

			if tt.seenBefore {
				r.setSeenBlockIndexSlot(b.Block.Slot, b.Block.ProposerIndex)
			}
			require.NoError(t, r.receiveAndBroadCastBlock(ctx, wsb, root, b.Block.Slot))
			require.Equal(t, tt.wantBroadcast, len(p.epochs))
			require.Equal(t, true, r.hasSeenBlockIndexSlot(b.Block.Slot, b.Block.ProposerIndex), "proposer and slot must be seen")
		})
	}
}

func TestRequestBlocksAccountable(t *testing.T) {
	genesisState, keys := util.DeterministicGenesisState(t, 64)
	require.NoError(t, genesisState.SetSlot(10))

	block := util.NewBeaconBlock()
	block.Block.Slot = 5
	var err error
	block.Signature, err = signing.ComputeDomainAndSign(genesisState, 0, block.Block, params.BeaconConfig().DomainBeaconProposer, keys[0])
	require.NoError(t, err)
	root, err := block.Block.HashTreeRoot()
	require.NoError(t, err)

	for _, tc := range []struct {
		name          string
		response      []*ethpb.SignedBeaconBlock
		expectedCount int
	}{
		{name: "served", response: []*ethpb.SignedBeaconBlock{block}, expectedCount: 0},
		{name: "not served", response: nil, expectedCount: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p1, p2 := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
			p1.Connect(p2)
			p1.Peers().Add(new(enr.Record), p2.PeerID(), nil, network.DirOutbound)

			chain := &mock.ChainService{
				State:               genesisState,
				FinalizedCheckPoint: &ethpb.Checkpoint{Epoch: 0, Root: make([]byte, 32)},
				Genesis:             time.Now().Add(-10 * params.BeaconConfig().SlotDuration()),
			}
			r := &Service{
				cfg: &config{
					p2p:   p1,
					chain: chain,
					clock: startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
				},
				slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
				seenPendingBlocks:   make(map[[32]byte]parentLink),
				ctx:                 t.Context(),
			}

			pcl := protocol.ID("/eth2/beacon_chain/req/beacon_blocks_by_root/1/ssz_snappy")
			p2.BHost.SetStreamHandler(pcl, func(stream network.Stream) {
				var out p2ptypes.BeaconBlockByRootsReq
				assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, &out))
				for _, blk := range tc.response {
					_, err := stream.Write([]byte{responseCodeSuccess})
					assert.NoError(t, err)
					_, err = p2.Encoding().EncodeWithMaxLength(stream, blk)
					assert.NoError(t, err)
				}
				assert.NoError(t, stream.Close())
			})

			r.requestBlocksAccountable(t.Context(), p2.PeerID(), [][32]byte{root}, nil)

			count, err := p1.Peers().Scorers().BadResponsesScorer().Count(p2.PeerID())
			require.NoError(t, err)
			require.Equal(t, tc.expectedCount, count)
		})
	}

	t.Run("request failed, no other peer asked", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		params.BeaconConfig().GloasForkEpoch = 1
		params.BeaconConfig().InitializeForkSchedule()

		attempts := 0
		s := parentRequestService(t, func(context.Context, any) (network.Stream, error) {
			attempts++
			return nil, errors.New("request failed")
		})

		pid := peer.ID("parent-peer")
		s.requestBlocksAccountable(s.ctx, pid, [][32]byte{{1}}, nil)
		require.Equal(t, 1, attempts)

		count, err := s.cfg.p2p.Peers().Scorers().BadResponsesScorer().Count(pid)
		require.NoError(t, err)
		require.Equal(t, 1, count)
	})
}

func TestProcessPendingBlocks_RequestsFirstMissingAncestor(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	params.BeaconConfig().FuluForkEpoch = 0
	params.BeaconConfig().GloasForkEpoch = 1
	params.BeaconConfig().InitializeForkSchedule()

	headState, _ := util.DeterministicGenesisStateFulu(t, 64)
	missingRoot := [32]byte{'m'}

	for _, tc := range []struct {
		name string
		// chain lists the pending blocks from the lowest slot, true for a block from the expected proposer.
		// The first block has missingRoot as parent.
		chain    []bool
		expected [][32]byte
	}{
		{
			name:     "block from the expected proposer requests its missing parent",
			chain:    []bool{true},
			expected: [][32]byte{missingRoot},
		},
		{
			name:     "block from another proposer requests nothing",
			chain:    []bool{false},
			expected: nil,
		},
		{
			name:     "block from the expected proposer requests the missing parent of its pending ancestors",
			chain:    []bool{false, false, true},
			expected: [][32]byte{missingRoot},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				mu        sync.Mutex
				requested = make(map[[32]byte]bool)
			)

			s := parentRequestService(t, func(_ context.Context, msg any) (network.Stream, error) {
				if req, ok := msg.(*p2ptypes.BeaconBlockByRootsReq); ok {
					mu.Lock()
					for _, root := range *req {
						requested[root] = true
					}
					mu.Unlock()
				}

				return nil, errors.New("request failed")
			})
			s.cfg.chain = &mock.ChainService{State: headState, FinalizedCheckPoint: &ethpb.Checkpoint{}}
			s.cfg.clock = startup.NewClock(time.Now().Add(-time.Duration(len(tc.chain)+1)*params.BeaconConfig().SlotDuration()), [32]byte{})

			parentRoot := missingRoot
			for i, expectedProposer := range tc.chain {
				slot := primitives.Slot(i + 1)
				proposer, err := helpers.BeaconProposerIndexAtSlot(t.Context(), headState, slot)
				require.NoError(t, err)
				if !expectedProposer {
					proposer = (proposer + 1) % 64
				}

				blk := util.NewBeaconBlock()
				blk.Block.Slot = slot
				blk.Block.ParentRoot = parentRoot[:]
				blk.Block.ProposerIndex = proposer
				signed, err := blocks.NewSignedBeaconBlock(blk)
				require.NoError(t, err)
				parentRoot, err = blk.Block.HashTreeRoot()
				require.NoError(t, err)

				s.pendingQueueLock.Lock()
				require.NoError(t, s.insertBlockToPendingQueue(slot, signed, parentRoot))
				s.pendingQueueLock.Unlock()
			}

			require.NoError(t, s.processPendingBlocks(t.Context()))

			mu.Lock()
			defer mu.Unlock()
			require.Equal(t, len(tc.expected), len(requested))
			for _, root := range tc.expected {
				require.Equal(t, true, requested[root])
			}
		})
	}
}

func TestFirstMissingAncestor(t *testing.T) {
	a, b, c, d := [32]byte{'a'}, [32]byte{'b'}, [32]byte{'c'}, [32]byte{'d'}

	// d -> c -> b -> a, with c and b pending and missing their parent.
	missingParents := map[[32]byte]parentLink{
		c: {root: b, childSlot: 3},
		b: {root: a, childSlot: 2},
	}

	testCases := []struct {
		name     string
		link     parentLink
		expected parentLink
	}{
		{
			name:     "parent not pending",
			link:     parentLink{root: d, childSlot: 5},
			expected: parentLink{root: d, childSlot: 5},
		},
		{
			name:     "one hop",
			link:     parentLink{root: b, childSlot: 3},
			expected: parentLink{root: a, childSlot: 2},
		},
		{
			name:     "several hops",
			link:     parentLink{root: c, childSlot: 4},
			expected: parentLink{root: a, childSlot: 2},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, firstMissingAncestor(missingParents, tc.link))
		})
	}
}
