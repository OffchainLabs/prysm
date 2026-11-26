package sync

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	p2ptypes "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/rand"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/libp2p/go-libp2p/core/network"
)

func makeSignedEnvelope(root [32]byte, slot primitives.Slot) *ethpb.SignedExecutionPayloadEnvelope {
	return &ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload: &enginev1.ExecutionPayloadGloas{
				ParentHash:    make([]byte, fieldparams.RootLength),
				FeeRecipient:  make([]byte, 20),
				StateRoot:     make([]byte, fieldparams.RootLength),
				ReceiptsRoot:  make([]byte, fieldparams.RootLength),
				LogsBloom:     make([]byte, 256),
				PrevRandao:    make([]byte, fieldparams.RootLength),
				BaseFeePerGas: make([]byte, fieldparams.RootLength),
				BlockHash:     make([]byte, fieldparams.RootLength),
				SlotNumber:    slot,
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
			BeaconBlockRoot:       root[:],
			ParentBeaconBlockRoot: make([]byte, fieldparams.RootLength),
		},
		Signature: make([]byte, fieldparams.BLSSignatureLength),
	}
}

func newEnvelopeFetchService(t *testing.T, p1 p2p.P2P) *Service {
	chain := &mock.ChainService{
		ValidatorsRoot: [32]byte{},
		Genesis:        time.Now().Add(-time.Hour),
	}
	r := &Service{
		cfg: &config{
			p2p:      p1,
			beaconDB: dbtest.SetupDB(t),
			chain:    chain,
			clock:    startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
		},
		pendingPayloadEnvelopes: make(map[[32]byte]map[uint64]interfaces.ROSignedExecutionPayloadEnvelope),
	}
	ctxMap, err := ContextByteVersionsForValRoot(chain.ValidatorsRoot)
	require.NoError(t, err)
	r.ctxMap = ctxMap
	return r
}

// Post-Gloas: an envelope is requested by root and queued even when no pending
// block for that root exists in the queue. This locks in the PR's removal of the
// per-block pendingBlockByRoot gate.
func TestFetchAndQueuePayloadEnvelopesForRoots_QueuesWithoutPendingBlock(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()

	p1, p2 := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
	p1.Connect(p2)

	r := newEnvelopeFetchService(t, p1)

	root := [32]byte{0xAA}
	env := makeSignedEnvelope(root, 1)

	protocolID := fmt.Sprintf("%s/ssz_snappy", p2p.RPCExecutionPayloadEnvelopesByRootTopicV1)
	var wg sync.WaitGroup
	wg.Add(1)
	p2.SetStreamHandler(protocolID, func(stream network.Stream) {
		defer wg.Done()
		req := new(p2ptypes.ExecutionPayloadEnvelopesByRootReq)
		assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, req))
		require.Equal(t, 1, len(*req))
		assert.Equal(t, root, (*req)[0])
		assert.NoError(t, WriteExecutionPayloadEnvelopeChunk(stream, p2.Encoding(), env))
		assert.NoError(t, stream.CloseWrite())
	})

	r.fetchAndQueuePayloadEnvelopesForRoots(t.Context(), p2.PeerID(), p2ptypes.BeaconBlockByRootsReq{root})

	if util.WaitTimeout(&wg, time.Second) {
		t.Fatal("Did not receive envelope-by-root request within 1 sec")
	}

	r.pendingEnvelopeLock.RLock()
	defer r.pendingEnvelopeLock.RUnlock()
	inner, ok := r.pendingPayloadEnvelopes[root]
	require.Equal(t, true, ok)
	require.Equal(t, 1, len(inner))
	assert.NotNil(t, inner[0])
}

// A future slot must not defeat finalization based pruning by pinning memory.
func TestQueuePendingPayloadEnvelopeFromRootRequest_RejectsFutureSlot(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	p1 := p2ptest.NewTestP2P(t)
	r := newEnvelopeFetchService(t, p1)

	env, err := blocks.WrappedROSignedExecutionPayloadEnvelope(makeSignedEnvelope([32]byte{0xDD}, 1_000_000))
	require.NoError(t, err)
	r.queuePendingPayloadEnvelopeFromRootRequest(env)

	r.pendingEnvelopeLock.RLock()
	defer r.pendingEnvelopeLock.RUnlock()
	assert.Equal(t, 0, len(r.pendingPayloadEnvelopes))
}

func TestQueuePendingPayloadEnvelopeFromRootRequest_RootsCap(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	p1 := p2ptest.NewTestP2P(t)
	r := newEnvelopeFetchService(t, p1)

	for i := range maxPendingPayloadRoots {
		env, err := blocks.WrappedROSignedExecutionPayloadEnvelope(makeSignedEnvelope([32]byte{byte(i), byte(i >> 8)}, 1))
		require.NoError(t, err)
		r.queuePendingPayloadEnvelopeFromRootRequest(env)
	}
	env, err := blocks.WrappedROSignedExecutionPayloadEnvelope(makeSignedEnvelope([32]byte{0xFF, 0xFF, 0xFF}, 1))
	require.NoError(t, err)
	r.queuePendingPayloadEnvelopeFromRootRequest(env)

	r.pendingEnvelopeLock.RLock()
	defer r.pendingEnvelopeLock.RUnlock()
	assert.Equal(t, maxPendingPayloadRoots, len(r.pendingPayloadEnvelopes))
}

func TestQueuePendingPayloadEnvelopeFromRootRequest_BuildersPerRootCap(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	p1 := p2ptest.NewTestP2P(t)
	r := newEnvelopeFetchService(t, p1)

	root := [32]byte{0x01}
	for i := 0; i <= maxPendingBuildersPerRoot; i++ {
		env := makeSignedEnvelope(root, 1)
		env.Message.BuilderIndex = primitives.BuilderIndex(i)
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		r.queuePendingPayloadEnvelopeFromRootRequest(wrapped)
	}

	r.pendingEnvelopeLock.RLock()
	defer r.pendingEnvelopeLock.RUnlock()
	assert.Equal(t, maxPendingBuildersPerRoot, len(r.pendingPayloadEnvelopes[root]))
}

// Pre-Gloas: the chain-level CurrentSlot() < gloasStartSlot gate short-circuits
// before any request is sent.
func TestFetchAndQueuePayloadEnvelopesForRoots_PreGloasNoRequest(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 1_000_000 // far enough ahead that CurrentSlot() is well before it
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()

	p1, p2 := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
	p1.Connect(p2)

	r := newEnvelopeFetchService(t, p1)

	protocolID := fmt.Sprintf("%s/ssz_snappy", p2p.RPCExecutionPayloadEnvelopesByRootTopicV1)
	p2.SetStreamHandler(protocolID, func(network.Stream) {
		t.Error("envelope request should not be sent before Gloas")
	})

	r.fetchAndQueuePayloadEnvelopesForRoots(t.Context(), p2.PeerID(), p2ptypes.BeaconBlockByRootsReq{{0xAA}})

	assert.Equal(t, 0, len(r.pendingPayloadEnvelopes))
}

// Post-Gloas: a root whose envelope is already in the DB is filtered out, so no
// request is sent for it.
func TestFetchAndQueuePayloadEnvelopesForRoots_SkipsRootAlreadyInDB(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()

	p1, p2 := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
	p1.Connect(p2)

	r := newEnvelopeFetchService(t, p1)

	root := bytesutil.ToBytes32([]byte{0xCC})
	env := makeSignedEnvelope(root, 1)
	require.NoError(t, r.cfg.beaconDB.SaveExecutionPayloadEnvelope(t.Context(), env))

	protocolID := fmt.Sprintf("%s/ssz_snappy", p2p.RPCExecutionPayloadEnvelopesByRootTopicV1)
	p2.SetStreamHandler(protocolID, func(network.Stream) {
		t.Error("no request should be sent for a root already present in the DB")
	})

	r.fetchAndQueuePayloadEnvelopesForRoots(t.Context(), p2.PeerID(), p2ptypes.BeaconBlockByRootsReq{root})

	assert.Equal(t, 0, len(r.pendingPayloadEnvelopes))
}

// setupGloasEnvelopeFetch sets Fulu and Gloas at genesis and returns a service on p1, connected to p2.
func setupGloasEnvelopeFetch(t *testing.T) (*Service, *p2ptest.TestP2P) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()

	p1, p2 := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
	p1.Connect(p2)
	return newEnvelopeFetchService(t, p1), p2
}

// serveEnvelopesByRoot answers p2's envelope requests by root with an envelope for every requested
// root, and returns the requests p2 received.
func serveEnvelopesByRoot(t *testing.T, p2 *p2ptest.TestP2P) func() []p2ptypes.ExecutionPayloadEnvelopesByRootReq {
	var mu sync.Mutex
	var reqs []p2ptypes.ExecutionPayloadEnvelopesByRootReq
	protocolID := fmt.Sprintf("%s/ssz_snappy", p2p.RPCExecutionPayloadEnvelopesByRootTopicV1)
	p2.SetStreamHandler(protocolID, func(stream network.Stream) {
		req := new(p2ptypes.ExecutionPayloadEnvelopesByRootReq)
		assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, req))
		mu.Lock()
		reqs = append(reqs, *req)
		mu.Unlock()
		for _, root := range *req {
			assert.NoError(t, WriteExecutionPayloadEnvelopeChunk(stream, p2.Encoding(), makeSignedEnvelope(root, 1)))
		}
		assert.NoError(t, stream.CloseWrite())
	})
	return func() []p2ptypes.ExecutionPayloadEnvelopesByRootReq {
		mu.Lock()
		defer mu.Unlock()
		return append([]p2ptypes.ExecutionPayloadEnvelopesByRootReq(nil), reqs...)
	}
}

// Post-Gloas: a root whose envelope is pending with its signature checked (it came by gossip, or
// from segments, before its block) is filtered out too. A request by root would bring at best the
// same builder's envelope again, which the pending queue drops.
func TestFetchAndQueuePayloadEnvelopesForRoots_SkipsRootWithCheckedPendingEnvelope(t *testing.T) {
	r, p2 := setupGloasEnvelopeFetch(t)
	requests := serveEnvelopesByRoot(t, p2)

	pendingRoot, otherRoot := [32]byte{0xCD}, [32]byte{0xCE}
	pending, err := blocks.WrappedROSignedExecutionPayloadEnvelope(makeSignedEnvelope(pendingRoot, 1))
	require.NoError(t, err)
	r.pendingPayloadEnvelopes[pendingRoot] = map[uint64]interfaces.ROSignedExecutionPayloadEnvelope{0: pending}

	before := counterValue(t, envelopesFetchedByRootCounter)
	r.fetchAndQueuePayloadEnvelopesForRoots(t.Context(), p2.PeerID(), p2ptypes.BeaconBlockByRootsReq{pendingRoot, otherRoot})

	require.Equal(t, fmt.Sprintf("%x", []p2ptypes.ExecutionPayloadEnvelopesByRootReq{{otherRoot}}), fmt.Sprintf("%x", requests()))
	require.Equal(t, before+1, counterValue(t, envelopesFetchedByRootCounter), "only the other root's envelope is fetched")
	r.pendingEnvelopeLock.RLock()
	defer r.pendingEnvelopeLock.RUnlock()
	assert.Equal(t, pending, r.pendingPayloadEnvelopes[pendingRoot][0], "the checked envelope stays")
}

// Post-Gloas: a pending entry that a request by root queued unverified, or a malformed one, holds
// no checked envelope, so its root is still requested.
func TestFetchAndQueuePayloadEnvelopesForRoots_RequestsRootWithoutCheckedPendingEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name  string
		entry func(r *Service, root [32]byte)
	}{
		{"fetched unverified", func(r *Service, root [32]byte) {
			env, err := blocks.WrappedROSignedExecutionPayloadEnvelope(makeSignedEnvelope(root, 1))
			require.NoError(t, err)
			r.pendingEnvelopeLock.Lock()
			defer r.pendingEnvelopeLock.Unlock()
			r.pendingPayloadEnvelopes[root] = map[uint64]interfaces.ROSignedExecutionPayloadEnvelope{0: env}
			r.markFetchedEnvelope(root, 0, env)
		}},
		{"malformed", func(r *Service, root [32]byte) {
			r.pendingPayloadEnvelopes[root] = map[uint64]interfaces.ROSignedExecutionPayloadEnvelope{0: nil}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, p2 := setupGloasEnvelopeFetch(t)
			requests := serveEnvelopesByRoot(t, p2)
			root := [32]byte{0xCF}
			tc.entry(r, root)

			r.fetchAndQueuePayloadEnvelopesForRoots(t.Context(), p2.PeerID(), p2ptypes.BeaconBlockByRootsReq{root})

			require.Equal(t, fmt.Sprintf("%x", []p2ptypes.ExecutionPayloadEnvelopesByRootReq{{root}}), fmt.Sprintf("%x", requests()))
		})
	}
}

// The path of an envelope that arrives before its block: the pending envelope asks for its block by
// root (sendBatchRootRequest), and each try of that request runs the optimistic envelope request
// beside it. A peer that doesn't have the block yet makes every try repeat. None of those tries may
// ask for the envelope the node holds.
func TestSendBatchRootRequest_NoEnvelopeRequestForCheckedPendingEnvelope(t *testing.T) {
	r, p2 := setupGloasEnvelopeFetch(t)
	requests := serveEnvelopesByRoot(t, p2)
	chain, ok := r.cfg.chain.(*mock.ChainService)
	require.Equal(t, true, ok)
	chain.FinalizedCheckPoint = &ethpb.Checkpoint{}
	r.cfg.p2p.Peers().SetConnectionState(p2.PeerID(), peers.Connected)
	r.cfg.p2p.Peers().SetChainState(p2.PeerID(), &ethpb.StatusV2{})

	root := [32]byte{0xEE}
	pending, err := blocks.WrappedROSignedExecutionPayloadEnvelope(makeSignedEnvelope(root, 1))
	require.NoError(t, err)
	r.pendingPayloadEnvelopes[root] = map[uint64]interfaces.ROSignedExecutionPayloadEnvelope{0: pending}

	// The peer answers the block request with no block: it doesn't have it yet.
	topic, err := p2p.TopicFromMessage(p2p.BeaconBlocksByRootsMessageName, slots.ToEpoch(r.cfg.clock.CurrentSlot()))
	require.NoError(t, err)
	var blockRequests atomic.Int32
	p2.SetStreamHandler(topic+p2.Encoding().ProtocolSuffix(), func(stream network.Stream) {
		blockRequests.Add(1)
		req := new(p2ptypes.BeaconBlockByRootsReq)
		assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, req))
		assert.NoError(t, stream.Close())
	})

	before := counterValue(t, envelopesFetchedByRootCounter)
	require.NoError(t, r.sendBatchRootRequest(t.Context(), [][32]byte{root}, rand.NewGenerator()))

	require.Equal(t, int32(numOfTries), blockRequests.Load(), "every try asks for the block")
	require.Equal(t, 0, len(requests()), "no try asks for the pending envelope")
	require.Equal(t, before, counterValue(t, envelopesFetchedByRootCounter))
}
