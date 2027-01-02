package sync

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	p2ptypes "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/attestation"
	"github.com/OffchainLabs/prysm/v7/runtime/interop"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	prysmTime "github.com/OffchainLabs/prysm/v7/time"
	"github.com/ethereum/go-ethereum/p2p/enr"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

var verifierLimit = 1000

// blocksByRootRecorder serves no blocks on p and reports every root requested of it.
func blocksByRootRecorder(p *p2ptest.TestP2P) <-chan [32]byte {
	roots := make(chan [32]byte, 64)
	handler := func(stream network.Stream) {
		req := new(p2ptypes.BeaconBlockByRootsReq)
		if err := p.Encoding().DecodeWithMaxLength(stream, req); err == nil {
			for _, r := range *req {
				roots <- r
			}
		}
		_ = stream.Close()
	}
	for _, topic := range []string{p2p.RPCBlocksByRootTopicV1, p2p.RPCBlocksByRootTopicV2} {
		p.BHost.SetStreamHandler(protocol.ID(topic+p.Encoding().ProtocolSuffix()), handler)
	}
	return roots
}

// envelopesByRootRecorder serves no envelopes on p and reports every root requested of it.
func envelopesByRootRecorder(p *p2ptest.TestP2P) <-chan [32]byte {
	roots := make(chan [32]byte, 64)
	p.BHost.SetStreamHandler(protocol.ID(p2p.RPCExecutionPayloadEnvelopesByRootTopicV1+p.Encoding().ProtocolSuffix()), func(stream network.Stream) {
		req := new(p2ptypes.ExecutionPayloadEnvelopesByRootReq)
		if err := p.Encoding().DecodeWithMaxLength(stream, req); err == nil {
			for _, r := range *req {
				roots <- r
			}
		}
		_ = stream.Close()
	})
	return roots
}

// pendingAttService returns a service that knows only the returned block, so pending attestations for
// any other root need a request.
func pendingAttService(t *testing.T, p *p2ptest.TestP2P) (*Service, [32]byte) {
	db := dbtest.SetupDB(t)
	blockA := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, blockA)
	rootA, err := blockA.Block.HashTreeRoot()
	require.NoError(t, err)
	stateA, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(t.Context(), stateA, rootA))

	chain := &mock.ChainService{
		Genesis:             prysmTime.Now(),
		FinalizedCheckPoint: &ethpb.Checkpoint{},
		ForkchoiceRoots:     map[[32]byte]bool{rootA: true},
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	r := &Service{
		ctx:                  ctx,
		cfg:                  &config{p2p: p, beaconDB: db, chain: chain, clock: startup.NewClock(chain.Genesis, chain.ValidatorsRoot)},
		blkRootToPendingAtts: make(map[[32]byte][]any),
		seenPendingBlocks:    make(map[[32]byte]parentLink),
		chainStarted:         &atomic.Bool{},
	}
	r.initCaches()
	return r, rootA
}

func pendingAttFor(root [32]byte, slot primitives.Slot) *ethpb.Attestation {
	return &ethpb.Attestation{Data: &ethpb.AttestationData{
		Slot:            slot,
		BeaconBlockRoot: root[:],
		Target:          &ethpb.Checkpoint{Root: make([]byte, 32)},
	}}
}

func TestProcessPendingAtts_RequestsBlockFromSender(t *testing.T) {
	p1 := p2ptest.NewTestP2P(t)
	sender := p2ptest.NewTestP2P(t)
	other := p2ptest.NewTestP2P(t)
	p1.Connect(sender)
	p1.Connect(other)
	senderRoots := blocksByRootRecorder(sender)
	otherRoots := blocksByRootRecorder(other)
	// Make other a best peer, which a random batch request would have picked.
	p1.Peers().Add(new(enr.Record), other.PeerID(), nil, network.DirOutbound)
	p1.Peers().SetConnectionState(other.PeerID(), peers.Connected)
	p1.Peers().SetChainState(other.PeerID(), &ethpb.StatusV2{})

	r, rootA := pendingAttService(t, p1)
	rootB := [32]byte{'B'}
	r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))

	require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))

	select {
	case got := <-senderRoots:
		require.Equal(t, rootB, got)
	case <-time.After(5 * time.Second):
		t.Fatal("block was not requested from the sender")
	}
	select {
	case got := <-otherRoots:
		t.Fatalf("block %#x was requested from a peer that sent no attestation for it", got)
	case <-time.After(200 * time.Millisecond):
	}
	require.Eventually(t, func() bool {
		r.pendingAttsLock.RLock()
		defer r.pendingAttsLock.RUnlock()
		return len(r.pendingAttRequestPeers) == 0
	}, 5*time.Second, 10*time.Millisecond, "in-flight request was not released")
}

func TestProcessPendingAtts_RequestsEnvelopeWithBlock(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()

	p1 := p2ptest.NewTestP2P(t)
	sender := p2ptest.NewTestP2P(t)
	p1.Connect(sender)
	blockRoots := blocksByRootRecorder(sender)
	envelopeRoots := envelopesByRootRecorder(sender)

	r, rootA := pendingAttService(t, p1)
	ctxMap, err := ContextByteVersionsForValRoot(r.cfg.chain.(*mock.ChainService).ValidatorsRoot)
	require.NoError(t, err)
	r.ctxMap = ctxMap
	r.pendingPayloadEnvelopes = make(map[[32]byte]map[uint64]interfaces.ROSignedExecutionPayloadEnvelope)
	rootB := [32]byte{'B'}
	r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))

	require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))

	for name, roots := range map[string]<-chan [32]byte{"block": blockRoots, "envelope": envelopeRoots} {
		select {
		case got := <-roots:
			require.Equal(t, rootB, got, name)
		case <-time.After(5 * time.Second):
			t.Fatalf("%s was not requested from the sender", name)
		}
	}
}

func TestProcessPendingAtts_BatchesRequestsPerSender(t *testing.T) {
	p1 := p2ptest.NewTestP2P(t)
	sender := p2ptest.NewTestP2P(t)
	p1.Connect(sender)
	senderRoots := blocksByRootRecorder(sender)

	r, rootA := pendingAttService(t, p1)
	rootB, rootC := [32]byte{'B'}, [32]byte{'C'}
	r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))
	r.savePendingAtt(sender.PeerID(), pendingAttFor(rootC, 1))

	require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))

	got := make(map[[32]byte]bool)
	for range 2 {
		select {
		case root := <-senderRoots:
			got[root] = true
		case <-time.After(5 * time.Second):
			t.Fatal("blocks were not requested from the sender")
		}
	}
	require.DeepEqual(t, map[[32]byte]bool{rootB: true, rootC: true}, got)
}

func TestProcessPendingAtts_OneRequestInFlightPerPeer(t *testing.T) {
	t.Run("busy sole sender is skipped", func(t *testing.T) {
		p1 := p2ptest.NewTestP2P(t)
		sender := p2ptest.NewTestP2P(t)
		p1.Connect(sender)
		senderRoots := blocksByRootRecorder(sender)

		r, rootA := pendingAttService(t, p1)
		rootB := [32]byte{'B'}
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))
		r.pendingAttRequestPeers[sender.PeerID()] = true

		require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))
		select {
		case got := <-senderRoots:
			t.Fatalf("unexpected request for block %#x", got)
		case <-time.After(200 * time.Millisecond):
		}
	})

	t.Run("busy sender falls back to another sender", func(t *testing.T) {
		p1 := p2ptest.NewTestP2P(t)
		busy := p2ptest.NewTestP2P(t)
		idle := p2ptest.NewTestP2P(t)
		p1.Connect(busy)
		p1.Connect(idle)
		busyRoots := blocksByRootRecorder(busy)
		idleRoots := blocksByRootRecorder(idle)

		r, rootA := pendingAttService(t, p1)
		rootB := [32]byte{'B'}
		r.savePendingAtt(busy.PeerID(), pendingAttFor(rootB, 1))
		r.savePendingAtt(idle.PeerID(), pendingAttFor(rootB, 2))
		r.pendingAttRequestPeers[busy.PeerID()] = true

		require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))
		select {
		case got := <-idleRoots:
			require.Equal(t, rootB, got)
		case <-time.After(5 * time.Second):
			t.Fatal("block was not requested from the idle sender")
		}
		select {
		case got := <-busyRoots:
			t.Fatalf("block %#x was requested from a peer with a request in flight", got)
		case <-time.After(200 * time.Millisecond):
		}
	})
}

func TestProcessPendingAtts_SkipsDisconnectedSender(t *testing.T) {
	t.Run("sole sender disconnected", func(t *testing.T) {
		p1 := p2ptest.NewTestP2P(t)
		gone := p2ptest.NewTestP2P(t)
		p1.Connect(gone)
		goneRoots := blocksByRootRecorder(gone)

		r, rootA := pendingAttService(t, p1)
		rootB := [32]byte{'B'}
		r.savePendingAtt(gone.PeerID(), pendingAttFor(rootB, 1))
		require.NoError(t, p1.BHost.Network().ClosePeer(gone.PeerID()))

		require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))
		select {
		case got := <-goneRoots:
			t.Fatalf("block %#x was requested from a disconnected peer", got)
		case <-time.After(200 * time.Millisecond):
		}

		r.pendingAttsLock.RLock()
		defer r.pendingAttsLock.RUnlock()
		require.Equal(t, 0, len(r.pendingAttSenders))
		require.Equal(t, 0, len(r.pendingAttRequestPeers))

		// The disconnected peer is not downscored.
		count, err := p1.Peers().Scorers().BadResponsesScorer().Count(gone.PeerID())
		if err == nil {
			require.Equal(t, 0, count)
		}
	})

	t.Run("connected sender asked instead", func(t *testing.T) {
		p1 := p2ptest.NewTestP2P(t)
		gone := p2ptest.NewTestP2P(t)
		connected := p2ptest.NewTestP2P(t)
		p1.Connect(gone)
		p1.Connect(connected)
		goneRoots := blocksByRootRecorder(gone)
		connectedRoots := blocksByRootRecorder(connected)

		r, rootA := pendingAttService(t, p1)
		rootB := [32]byte{'B'}
		r.savePendingAtt(gone.PeerID(), pendingAttFor(rootB, 1))
		r.savePendingAtt(connected.PeerID(), pendingAttFor(rootB, 2))
		require.NoError(t, p1.BHost.Network().ClosePeer(gone.PeerID()))

		require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))
		select {
		case got := <-connectedRoots:
			require.Equal(t, rootB, got)
		case <-time.After(5 * time.Second):
			t.Fatal("block was not requested from the connected sender")
		}
		select {
		case got := <-goneRoots:
			t.Fatalf("block %#x was requested from a disconnected peer", got)
		case <-time.After(200 * time.Millisecond):
		}

		r.pendingAttsLock.RLock()
		defer r.pendingAttsLock.RUnlock()
		_, known := r.pendingAttSenders[rootB][gone.PeerID()]
		require.Equal(t, false, known)
	})
}

func TestProcessPendingAtts_DownscoresSenderNotServingBlock(t *testing.T) {
	setup := func(t *testing.T) (*Service, *p2ptest.TestP2P, *p2ptest.TestP2P, [32]byte) {
		p1 := p2ptest.NewTestP2P(t)
		sender := p2ptest.NewTestP2P(t)
		p1.Connect(sender)
		r, rootA := pendingAttService(t, p1)
		return r, p1, sender, rootA
	}
	waitRequestDone := func(t *testing.T, r *Service) {
		require.Eventually(t, func() bool {
			r.pendingAttsLock.RLock()
			defer r.pendingAttsLock.RUnlock()
			return len(r.pendingAttRequestPeers) == 0
		}, 5*time.Second, 10*time.Millisecond, "in-flight request was not released")
	}

	t.Run("block not served", func(t *testing.T) {
		r, p1, sender, rootA := setup(t)
		senderRoots := blocksByRootRecorder(sender)
		rootB, rootC := [32]byte{'B'}, [32]byte{'C'}
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootC, 1))

		require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))
		<-senderRoots
		waitRequestDone(t, r)

		// One request with missing blocks counts as a single bad response.
		count, err := p1.Peers().Scorers().BadResponsesScorer().Count(sender.PeerID())
		require.NoError(t, err)
		require.Equal(t, 1, count)

		// The sender is no longer asked for the blocks it did not serve.
		r.pendingAttsLock.RLock()
		defer r.pendingAttsLock.RUnlock()
		require.DeepEqual(t, map[peer.ID]bool{sender.PeerID(): false}, r.pendingAttSenders[rootB])
		require.DeepEqual(t, map[peer.ID]bool{sender.PeerID(): false}, r.pendingAttSenders[rootC])
	})

	t.Run("failing sender is not asked again for the same root", func(t *testing.T) {
		r, p1, sender, rootA := setup(t)
		senderRoots := blocksByRootRecorder(sender)
		rootB := [32]byte{'B'}
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))
		r.requestBlockForPendingAtt(sender.PeerID(), rootB, true)
		<-senderRoots
		waitRequestDone(t, r)

		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 2))
		r.requestBlockForPendingAtt(sender.PeerID(), rootB, true)
		require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))
		select {
		case got := <-senderRoots:
			t.Fatalf("block %#x was requested again from the sender that did not serve it", got)
		case <-time.After(200 * time.Millisecond):
		}

		count, err := p1.Peers().Scorers().BadResponsesScorer().Count(sender.PeerID())
		require.NoError(t, err)
		require.Equal(t, 1, count)

		rootC := [32]byte{'C'}
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootC, 1))
		r.requestBlockForPendingAtt(sender.PeerID(), rootC, true)
		select {
		case got := <-senderRoots:
			require.Equal(t, rootC, got)
		case <-time.After(5 * time.Second):
			t.Fatal("another root was not requested from the sender")
		}
	})

	t.Run("other sender asked next", func(t *testing.T) {
		r, _, failing, rootA := setup(t)
		other := p2ptest.NewTestP2P(t)
		r.cfg.p2p.(*p2ptest.TestP2P).Connect(other)
		failingRoots := blocksByRootRecorder(failing)
		otherRoots := blocksByRootRecorder(other)
		rootB := [32]byte{'B'}

		r.savePendingAtt(failing.PeerID(), pendingAttFor(rootB, 1))
		require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))
		<-failingRoots
		waitRequestDone(t, r)

		r.savePendingAtt(other.PeerID(), pendingAttFor(rootB, 2))
		require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))
		select {
		case got := <-otherRoots:
			require.Equal(t, rootB, got)
		case <-time.After(5 * time.Second):
			t.Fatal("block was not requested from the other sender")
		}
		select {
		case got := <-failingRoots:
			t.Fatalf("block %#x was requested again from the sender that did not serve it", got)
		case <-time.After(200 * time.Millisecond):
		}
	})

	t.Run("block obtained", func(t *testing.T) {
		r, p1, sender, rootA := setup(t)
		rootB := [32]byte{'B'}
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))
		// Stand in for the sender serving the block: it lands in the pending block queue before the stream closes.
		for _, topic := range []string{p2p.RPCBlocksByRootTopicV1, p2p.RPCBlocksByRootTopicV2} {
			sender.BHost.SetStreamHandler(protocol.ID(topic+sender.Encoding().ProtocolSuffix()), func(stream network.Stream) {
				r.pendingQueueLock.Lock()
				r.seenPendingBlocks[rootB] = parentLink{}
				r.pendingQueueLock.Unlock()
				_ = stream.Close()
			})
		}

		require.NoError(t, r.processPendingAttsForBlock(r.ctx, rootA))
		require.Eventually(t, func() bool { return r.isBlockInQueue(rootB) }, 5*time.Second, 10*time.Millisecond)
		waitRequestDone(t, r)

		count, err := p1.Peers().Scorers().BadResponsesScorer().Count(sender.PeerID())
		if err == nil {
			require.Equal(t, 0, count)
		}

		r.pendingAttsLock.RLock()
		defer r.pendingAttsLock.RUnlock()
		require.DeepEqual(t, map[peer.ID]bool{sender.PeerID(): true}, r.pendingAttSenders[rootB])
	})
}

func TestShouldVerifyForUnknownBlock(t *testing.T) {
	rootB := [32]byte{'B'}
	tests := []struct {
		name          string
		setup         func(r *Service)
		unknownTarget bool
		want          bool
	}{
		{name: "known target", want: true},
		{name: "unknown target", unknownTarget: true},
		{name: "root already verified", setup: func(r *Service) { r.pendingAttVerifiedRoots[rootB] = true }},
		{name: "block in the pending queue", setup: func(r *Service) { r.seenPendingBlocks[rootB] = parentLink{} }},
		{name: "block being synced", setup: func(r *Service) { r.cfg.chain.(*mock.ChainService).SyncingRoot = rootB }},
		{name: "block in forkchoice", setup: func(r *Service) { r.cfg.chain.(*mock.ChainService).ForkchoiceRoots[rootB] = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, rootA := pendingAttService(t, p2ptest.NewTestP2P(t))
			if tt.setup != nil {
				tt.setup(r)
			}
			target := &ethpb.Checkpoint{Root: rootA[:]}
			if tt.unknownTarget {
				target.Root = bytesutil.PadTo([]byte{'T'}, 32)
			}
			require.Equal(t, tt.want, r.shouldVerifyForUnknownBlock(rootB, target))
		})
	}
}

func TestRequestBlockForPendingAtt(t *testing.T) {
	rootB := [32]byte{'B'}
	setup := func(t *testing.T) (*Service, *p2ptest.TestP2P, <-chan [32]byte) {
		p1 := p2ptest.NewTestP2P(t)
		sender := p2ptest.NewTestP2P(t)
		p1.Connect(sender)
		r, _ := pendingAttService(t, p1)
		return r, sender, blocksByRootRecorder(sender)
	}
	requireNoRequest := func(t *testing.T, roots <-chan [32]byte) {
		select {
		case got := <-roots:
			t.Fatalf("unexpected request for block %#x", got)
		case <-time.After(200 * time.Millisecond):
		}
	}
	requireRequest := func(t *testing.T, roots <-chan [32]byte) {
		select {
		case got := <-roots:
			require.Equal(t, rootB, got)
		case <-time.After(5 * time.Second):
			t.Fatal("block was not requested")
		}
	}
	isVerified := func(r *Service) bool {
		r.pendingAttsLock.RLock()
		defer r.pendingAttsLock.RUnlock()
		return r.pendingAttVerifiedRoots[rootB]
	}

	t.Run("verified root is requested from the sender", func(t *testing.T) {
		r, sender, roots := setup(t)
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))
		r.requestBlockForPendingAtt(sender.PeerID(), rootB, true)
		requireRequest(t, roots)
		require.Equal(t, true, isVerified(r))
	})

	t.Run("unverified root is not requested", func(t *testing.T) {
		r, sender, roots := setup(t)
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))
		r.requestBlockForPendingAtt(sender.PeerID(), rootB, false)
		requireNoRequest(t, roots)
		require.Equal(t, false, isVerified(r))
	})

	t.Run("root without pending attestations is not marked", func(t *testing.T) {
		r, sender, roots := setup(t)
		r.requestBlockForPendingAtt(sender.PeerID(), rootB, true)
		requireNoRequest(t, roots)
		require.Equal(t, false, isVerified(r))
	})

	t.Run("incoming block is marked verified without a request", func(t *testing.T) {
		r, sender, roots := setup(t)
		r.cfg.chain.(*mock.ChainService).SyncingRoot = rootB
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))
		r.requestBlockForPendingAtt(sender.PeerID(), rootB, true)
		requireNoRequest(t, roots)
		require.Equal(t, true, isVerified(r))
	})

	t.Run("root with a request in flight is not requested again", func(t *testing.T) {
		r, sender, roots := setup(t)
		r.pendingAttVerifiedRoots[rootB] = true
		r.pendingAttRequestedRoots[rootB] = true
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))
		r.requestBlockForPendingAtt(sender.PeerID(), rootB, false)
		requireNoRequest(t, roots)
	})

	t.Run("busy sender marks the root verified and the next sender is asked unverified", func(t *testing.T) {
		r, busy, busyRoots := setup(t)
		idle := p2ptest.NewTestP2P(t)
		r.cfg.p2p.(*p2ptest.TestP2P).Connect(idle)
		idleRoots := blocksByRootRecorder(idle)

		r.pendingAttRequestPeers[busy.PeerID()] = true
		r.savePendingAtt(busy.PeerID(), pendingAttFor(rootB, 1))
		r.requestBlockForPendingAtt(busy.PeerID(), rootB, true)
		requireNoRequest(t, busyRoots)
		require.Equal(t, true, isVerified(r))

		r.savePendingAtt(idle.PeerID(), pendingAttFor(rootB, 2))
		r.requestBlockForPendingAtt(idle.PeerID(), rootB, false)
		requireRequest(t, idleRoots)
		requireNoRequest(t, busyRoots)
	})

	t.Run("failed request keeps the root verified and allows a new request", func(t *testing.T) {
		r, sender, roots := setup(t)
		r.savePendingAtt(sender.PeerID(), pendingAttFor(rootB, 1))
		r.requestBlockForPendingAtt(sender.PeerID(), rootB, true)
		requireRequest(t, roots)
		require.Eventually(t, func() bool {
			r.pendingAttsLock.RLock()
			defer r.pendingAttsLock.RUnlock()
			return len(r.pendingAttRequestPeers) == 0
		}, 5*time.Second, 10*time.Millisecond, "in-flight request was not released")

		r.pendingAttsLock.RLock()
		defer r.pendingAttsLock.RUnlock()
		require.Equal(t, true, r.pendingAttVerifiedRoots[rootB])
		require.Equal(t, false, r.pendingAttRequestedRoots[rootB])
	})
}

func TestProcessPendingAtts_HasBlockSaveUnaggregatedAtt(t *testing.T) {
	hook := logTest.NewGlobal()
	db := dbtest.SetupDB(t)
	p1 := p2ptest.NewTestP2P(t)
	validators := uint64(256)

	beaconState, privKeys := util.DeterministicGenesisState(t, validators)

	sb := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, sb)
	root, err := sb.Block.HashTreeRoot()
	require.NoError(t, err)

	aggBits := bitfield.NewBitlist(8)
	aggBits.SetBitAt(1, true)
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
		},
		AggregationBits: aggBits,
	}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.Data.CommitteeIndex)
	assert.NoError(t, err)
	attestingIndices, err := attestation.AttestingIndices(att, committee)
	require.NoError(t, err)
	attesterDomain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	require.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	for _, i := range attestingIndices {
		att.Signature = privKeys[i].Sign(hashTreeRoot[:]).Marshal()
	}

	require.NoError(t, beaconState.SetGenesisTime(time.Now()))

	chain := &mock.ChainService{Genesis: time.Now(),
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Root:  att.Data.BeaconBlockRoot,
			Epoch: 0,
		},
	}

	done := make(chan *feed.Event, 1)
	defer close(done)
	opn := mock.NewEventFeedWrapper()
	sub := opn.Subscribe(done)
	defer sub.Unsubscribe()
	ctx, cancel := context.WithCancel(t.Context())
	r := &Service{
		ctx: ctx,
		cfg: &config{
			p2p:                 p1,
			beaconDB:            db,
			chain:               chain,
			clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attPool:             attestations.NewPool(),
			attestationNotifier: &mock.SimpleNotifier{Feed: opn},
		},
		blkRootToPendingAtts:             make(map[[32]byte][]any),
		seenUnAggregatedAttestationCache: lruwrpr.New(10),
		signatureChan:                    make(chan *signatureVerifier, verifierLimit),
	}
	go r.verifierRoutine()

	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, r.cfg.beaconDB.SaveState(t.Context(), s, root))

	require.NoError(t, r.cfg.beaconDB.SaveState(t.Context(), s, root))

	r.blkRootToPendingAtts[root] = []any{att}
	require.NoError(t, r.processPendingAttsForBlock(t.Context(), root))

	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case received := <-done:
				// make sure a single att was sent
				require.Equal(t, operation.UnaggregatedAttReceived, int(received.Type))
				return
			case <-ctx.Done():
				return
			}
		}
	})
	atts := r.cfg.attPool.UnaggregatedAttestations()
	assert.Equal(t, 1, len(atts), "Did not save unaggregated att")
	assert.DeepEqual(t, att, atts[0], "Incorrect saved att")
	assert.Equal(t, 0, len(r.cfg.attPool.AggregatedAttestations()), "Did save aggregated att")
	require.LogsContain(t, hook, "Verified and saved pending attestations to pool")
	wg.Wait()
	cancel()
}

func TestProcessPendingAtts_HasBlockSaveUnaggregatedAttElectra(t *testing.T) {
	hook := logTest.NewGlobal()
	db := dbtest.SetupDB(t)
	p1 := p2ptest.NewTestP2P(t)
	validators := uint64(256)

	beaconState, privKeys := util.DeterministicGenesisStateElectra(t, validators)

	sb := util.NewBeaconBlockElectra()
	util.SaveBlock(t, t.Context(), db, sb)
	root, err := sb.Block.HashTreeRoot()
	require.NoError(t, err)

	att := &ethpb.SingleAttestation{
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
		},
	}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.Data.CommitteeIndex)
	assert.NoError(t, err)
	att.AttesterIndex = committee[0]
	attesterDomain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	require.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	att.Signature = privKeys[committee[0]].Sign(hashTreeRoot[:]).Marshal()

	require.NoError(t, beaconState.SetGenesisTime(time.Now()))

	chain := &mock.ChainService{Genesis: time.Now(),
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Root:  att.Data.BeaconBlockRoot,
			Epoch: 0,
		},
	}
	done := make(chan *feed.Event, 1)
	defer close(done)
	opn := mock.NewEventFeedWrapper()
	sub := opn.Subscribe(done)
	defer sub.Unsubscribe()
	ctx, cancel := context.WithCancel(t.Context())
	r := &Service{
		ctx: ctx,
		cfg: &config{
			p2p:                 p1,
			beaconDB:            db,
			chain:               chain,
			clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attPool:             attestations.NewPool(),
			attestationNotifier: &mock.SimpleNotifier{Feed: opn},
		},
		blkRootToPendingAtts:             make(map[[32]byte][]any),
		seenUnAggregatedAttestationCache: lruwrpr.New(10),
		signatureChan:                    make(chan *signatureVerifier, verifierLimit),
	}
	go r.verifierRoutine()

	s, err := util.NewBeaconStateElectra()
	require.NoError(t, err)
	require.NoError(t, r.cfg.beaconDB.SaveState(t.Context(), s, root))

	require.NoError(t, r.cfg.beaconDB.SaveState(t.Context(), s, root))

	r.blkRootToPendingAtts[root] = []any{att}
	require.NoError(t, r.processPendingAttsForBlock(t.Context(), root))
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case received := <-done:
				// make sure a single att was sent
				require.Equal(t, operation.SingleAttReceived, int(received.Type))
				return
			case <-ctx.Done():
				return
			}
		}
	})
	atts := r.cfg.attPool.UnaggregatedAttestations()
	require.Equal(t, 1, len(atts), "Did not save unaggregated att")
	assert.DeepEqual(t, att.ToAttestationElectra(committee), atts[0], "Incorrect saved att")
	assert.Equal(t, 0, len(r.cfg.attPool.AggregatedAttestations()), "Did save aggregated att")
	require.LogsContain(t, hook, "Verified and saved pending attestations to pool")
	wg.Wait()
	cancel()
}

func TestProcessPendingAtts_HasBlockSaveUnAggregatedAttElectra_VerifyAlreadySeen(t *testing.T) {
	// Setup configuration and fork version schedule.
	params.SetupTestConfigCleanup(t)
	params.BeaconConfig().InitializeForkSchedule()

	// Initialize logging, database, and P2P components.
	hook := logTest.NewGlobal()
	db := dbtest.SetupDB(t)
	p1 := p2ptest.NewTestP2P(t)
	validators := uint64(256)
	currentSlot := 1 + (primitives.Slot(params.BeaconConfig().ElectraForkEpoch) * params.BeaconConfig().SlotsPerEpoch)
	genesisOffset := time.Duration(currentSlot) * time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second
	clock := startup.NewClock(time.Now().Add(-1*genesisOffset), params.BeaconConfig().GenesisValidatorsRoot)

	// Create genesis state and associated keys.
	beaconState, privKeys := util.DeterministicGenesisStateElectra(t, validators)
	require.NoError(t, beaconState.SetSlot(clock.CurrentSlot()))

	sb := util.NewBeaconBlockElectra()
	sb.Block.Slot = clock.CurrentSlot()
	util.SaveBlock(t, t.Context(), db, sb)

	// Save state with block root.
	root, err := sb.Block.HashTreeRoot()
	require.NoError(t, err)

	// Build a new attestation and its aggregate proof.
	att := &ethpb.SingleAttestation{
		Data: &ethpb.AttestationData{
			Slot:            clock.CurrentSlot(),
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: clock.CurrentEpoch() - 1, Root: make([]byte, fieldparams.RootLength)},
			Target:          &ethpb.Checkpoint{Epoch: clock.CurrentEpoch(), Root: root[:]},
			CommitteeIndex:  0,
		},
	}

	// Retrieve the beacon committee and set the attester index.
	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.CommitteeId)
	assert.NoError(t, err)
	att.AttesterIndex = committee[0]

	// Compute attester domain and signature.
	attesterDomain, err := signing.Domain(beaconState.Fork(), clock.CurrentEpoch(), params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	require.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	att.SetSignature(privKeys[committee[0]].Sign(hashTreeRoot[:]).Marshal())

	// Set the genesis time.
	require.NoError(t, beaconState.SetGenesisTime(time.Now()))

	// Setup the chain service mock.
	chain := &mock.ChainService{
		Genesis: time.Now(),
		State:   beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Root:  att.Data.BeaconBlockRoot,
			Epoch: clock.CurrentEpoch() - 2,
		},
	}

	// Setup event feed and subscription.
	done := make(chan *feed.Event, 1)
	defer close(done)
	opn := mock.NewEventFeedWrapper()
	sub := opn.Subscribe(done)
	defer sub.Unsubscribe()

	// Create context and service configuration.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := &Service{
		ctx: ctx,
		cfg: &config{
			initialSync:         &mockSync.Sync{IsSyncing: false},
			p2p:                 p1,
			beaconDB:            db,
			chain:               chain,
			clock:               clock,
			attPool:             attestations.NewPool(),
			attestationNotifier: &mock.SimpleNotifier{Feed: opn},
		},
		blkRootToPendingAtts:             make(map[[32]byte][]any),
		seenUnAggregatedAttestationCache: lruwrpr.New(10),
		signatureChan:                    make(chan *signatureVerifier, verifierLimit),
	}
	go r.verifierRoutine()

	// Save a new beacon state and link it with the block root.
	slotOpt := func(s *ethpb.BeaconStateElectra) error { s.Slot = clock.CurrentSlot(); return nil }
	s, err := util.NewBeaconStateElectra(slotOpt)
	require.NoError(t, err)
	require.NoError(t, r.cfg.beaconDB.SaveState(t.Context(), s, root))

	// Add the pending attestation.
	r.blkRootToPendingAtts[root] = []any{
		att,
	}
	require.NoError(t, r.processPendingAttsForBlock(t.Context(), root))

	// Verify that the event feed receives the expected attestation.
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case received := <-done:
				// Ensure a single attestation event was sent.
				require.Equal(t, operation.SingleAttReceived, int(received.Type))
				return
			case <-ctx.Done():
				return
			}
		}
	})

	// Verify unaggregated attestations are saved correctly.
	atts := r.cfg.attPool.UnaggregatedAttestations()
	require.Equal(t, 1, len(atts), "Did not save unaggregated att")
	assert.DeepEqual(t, att.ToAttestationElectra(committee), atts[0], "Incorrect saved att")
	assert.Equal(t, 0, len(r.cfg.attPool.AggregatedAttestations()), "Did save aggregated att")
	require.LogsContain(t, hook, "Verified and saved pending attestations to pool")

	// Encode the attestation for pubsub and decode the message.
	buf := new(bytes.Buffer)
	_, err = p1.Encoding().EncodeGossip(buf, att)
	require.NoError(t, err)
	digest := r.currentForkDigest()
	topic := fmt.Sprintf("/eth2/%x/beacon_attestation_1", digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	_, err = r.decodePubsubMessage(m)
	require.NoError(t, err)

	// Validate the pubsub message and ignore it as it should already been seen.
	res, err := r.validateCommitteeIndexBeaconAttestation(ctx, "", m)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, res)

	// Wait for the event to complete.
	wg.Wait()
	cancel()
}

func TestProcessPendingAtts_ChecksCommitteeIndex(t *testing.T) {
	tests := []struct {
		name        string
		attSlot     primitives.Slot
		blockSlot   primitives.Slot
		dataIndex   primitives.CommitteeIndex
		committeeID primitives.CommitteeIndex
		gloas       bool
		hasPayload  bool
		saved       bool
	}{
		{name: "electra index 0", saved: true},
		{name: "electra index 1", dataIndex: 1},
		{name: "electra committee out of range", committeeID: 8},
		{name: "gloas index 0", gloas: true, attSlot: 1, blockSlot: 1, saved: true},
		{name: "gloas index 1 for an earlier block", gloas: true, attSlot: 1, hasPayload: true, dataIndex: 1, saved: true},
		{name: "gloas index 1 for a same slot block", gloas: true, attSlot: 1, blockSlot: 1, hasPayload: true, dataIndex: 1},
		{name: "gloas index 1 without payload", gloas: true, attSlot: 1, dataIndex: 1},
		{name: "gloas index 2", gloas: true, attSlot: 1, hasPayload: true, dataIndex: 2},
		{name: "gloas committee out of range", gloas: true, attSlot: 1, blockSlot: 1, committeeID: 8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				st       state.BeaconState
				privKeys []bls.SecretKey
				blk      any
			)
			if tt.gloas {
				params.SetupTestConfigCleanup(t)
				cfg := params.BeaconConfig().Copy()
				cfg.FuluForkEpoch = 0
				cfg.GloasForkEpoch = 0
				params.OverrideBeaconConfig(cfg)
				params.BeaconConfig().InitializeForkSchedule()

				st, privKeys = util.DeterministicGenesisStateGloas(t, 256)
				b := util.NewBeaconBlockGloas()
				b.Block.Slot = tt.blockSlot
				blk = b
			} else {
				st, privKeys = util.DeterministicGenesisStateElectra(t, 256)
				b := util.NewBeaconBlockElectra()
				b.Block.Slot = tt.blockSlot
				blk = b
			}
			require.NoError(t, st.SetGenesisTime(time.Now()))

			db := dbtest.SetupDB(t)
			root, err := util.SaveBlock(t, t.Context(), db, blk).Block().HashTreeRoot()
			require.NoError(t, err)
			require.NoError(t, db.SaveState(t.Context(), st, root))

			committee, err := helpers.BeaconCommitteeFromState(t.Context(), st, tt.attSlot, tt.committeeID)
			require.NoError(t, err)
			att := &ethpb.SingleAttestation{
				CommitteeId:   tt.committeeID,
				AttesterIndex: committee[0],
				Data: &ethpb.AttestationData{
					Slot:            tt.attSlot,
					CommitteeIndex:  tt.dataIndex,
					BeaconBlockRoot: root[:],
					Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
					Target:          &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
				},
			}
			domain, err := signing.Domain(st.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
			require.NoError(t, err)
			signingRoot, err := signing.ComputeSigningRoot(att.Data, domain)
			require.NoError(t, err)
			att.Signature = privKeys[att.AttesterIndex].Sign(signingRoot[:]).Marshal()

			chain := &mock.ChainService{
				Genesis:             time.Now(),
				State:               st,
				BlockSlot:           tt.blockSlot,
				FinalizedCheckPoint: &ethpb.Checkpoint{Root: root[:], Epoch: 0},
			}
			if tt.hasPayload {
				chain.ForkchoiceRoots = map[[32]byte]bool{root: true}
			}

			p1 := p2ptest.NewTestP2P(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := &Service{
				ctx: ctx,
				cfg: &config{
					p2p:                 p1,
					beaconDB:            db,
					chain:               chain,
					clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
					attPool:             attestations.NewPool(),
					attestationNotifier: &mock.SimpleNotifier{Feed: mock.NewEventFeedWrapper()},
				},
				blkRootToPendingAtts:             make(map[[32]byte][]any),
				seenUnAggregatedAttestationCache: lruwrpr.New(10),
				badPayloadCache:                  lruwrpr.New(10),
				signatureChan:                    make(chan *signatureVerifier, verifierLimit),
			}
			go r.verifierRoutine()

			r.blkRootToPendingAtts[root] = []any{att}
			require.NoError(t, r.processPendingAttsForBlock(t.Context(), root))

			saved := 0
			if tt.saved {
				saved = 1
			}
			require.Equal(t, saved, len(r.cfg.attPool.UnaggregatedAttestations()))
			require.Equal(t, tt.saved, p1.BroadcastCalled.Load())
		})
	}
}

func TestProcessPendingAtts_NoBroadcastWithBadSignature(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())

	db := dbtest.SetupDB(t)
	p2p := p2ptest.NewTestP2P(t)
	st, privKeys := util.DeterministicGenesisState(t, 256)
	require.NoError(t, st.SetGenesisTime(time.Now()))
	b := util.NewBeaconBlock()
	r32, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	util.SaveBlock(t, t.Context(), db, b)
	require.NoError(t, db.SaveState(t.Context(), st, r32))

	chain := &mock.ChainService{
		State:   st,
		Genesis: prysmTime.Now(),
		DB:      db,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Root:  r32[:],
			Epoch: 0,
		},
	}

	s := &Service{
		ctx: ctx,
		cfg: &config{
			p2p:      p2p,
			beaconDB: db,
			chain:    chain,
			clock:    startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attPool:  attestations.NewPool(),
		},
		blkRootToPendingAtts:           make(map[[32]byte][]any),
		signatureChan:                  make(chan *signatureVerifier, verifierLimit),
		seenAggregatedAttestationCache: lruwrpr.New(10),
	}
	go s.verifierRoutine()

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), st, 0, 0)
	assert.NoError(t, err)
	// Arbitrary aggregator index for testing purposes.
	aggregatorIndex := committee[0]

	priv, err := bls.RandKey()
	require.NoError(t, err)
	aggBits := bitfield.NewBitlist(8)
	aggBits.SetBitAt(1, true)

	a := &ethpb.AggregateAttestationAndProof{
		Aggregate: &ethpb.Attestation{
			Signature:       priv.Sign([]byte("foo")).Marshal(),
			AggregationBits: aggBits,
			Data:            util.HydrateAttestationData(&ethpb.AttestationData{}),
		},
		AggregatorIndex: aggregatorIndex,
		SelectionProof:  make([]byte, fieldparams.BLSSignatureLength),
	}

	s.blkRootToPendingAtts[r32] = []any{&ethpb.SignedAggregateAttestationAndProof{Message: a, Signature: make([]byte, fieldparams.BLSSignatureLength)}}
	require.NoError(t, s.processPendingAttsForBlock(t.Context(), r32))

	assert.Equal(t, false, p2p.BroadcastCalled.Load(), "Broadcasted bad aggregate")

	// Clear pool.
	err = s.cfg.attPool.DeleteUnaggregatedAttestation(a.Aggregate)
	require.NoError(t, err)

	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: r32[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: r32[:]},
		},
		AggregationBits: aggBits,
	}

	attestingIndices, err := attestation.AttestingIndices(att, committee)
	require.NoError(t, err)
	attesterDomain, err := signing.Domain(st.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	for _, i := range attestingIndices {
		att.Signature = privKeys[i].Sign(hashTreeRoot[:]).Marshal()
	}

	sszSlot := primitives.SSZUint64(att.Data.Slot)
	sig, err := signing.ComputeDomainAndSign(st, 0, &sszSlot, params.BeaconConfig().DomainSelectionProof, privKeys[aggregatorIndex])
	require.NoError(t, err)
	aggregateAndProof := &ethpb.AggregateAttestationAndProof{
		SelectionProof:  sig,
		Aggregate:       att,
		AggregatorIndex: aggregatorIndex,
	}
	aggreSig, err := signing.ComputeDomainAndSign(st, 0, aggregateAndProof, params.BeaconConfig().DomainAggregateAndProof, privKeys[aggregatorIndex])
	require.NoError(t, err)

	s.blkRootToPendingAtts[r32] = []any{&ethpb.SignedAggregateAttestationAndProof{Message: aggregateAndProof, Signature: aggreSig}}
	require.NoError(t, s.processPendingAttsForBlock(t.Context(), r32))

	assert.Equal(t, true, p2p.BroadcastCalled.Load(), "The good aggregate was not broadcasted")

	cancel()
}

func TestProcessPendingAtts_HasBlockSaveAggregatedAtt(t *testing.T) {
	hook := logTest.NewGlobal()
	db := dbtest.SetupDB(t)
	p1 := p2ptest.NewTestP2P(t)
	validators := uint64(256)

	beaconState, privKeys := util.DeterministicGenesisState(t, validators)

	sb := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, sb)
	root, err := sb.Block.HashTreeRoot()
	require.NoError(t, err)

	aggBits := bitfield.NewBitlist(validators / uint64(params.BeaconConfig().SlotsPerEpoch))
	aggBits.SetBitAt(0, true)
	aggBits.SetBitAt(1, true)
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
		},
		AggregationBits: aggBits,
	}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.Data.CommitteeIndex)
	assert.NoError(t, err)
	attestingIndices, err := attestation.AttestingIndices(att, committee)
	require.NoError(t, err)
	attesterDomain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	require.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	sigs := make([]bls.Signature, len(attestingIndices))
	for i, indice := range attestingIndices {
		sig := privKeys[indice].Sign(hashTreeRoot[:])
		sigs[i] = sig
	}
	att.Signature = bls.AggregateSignatures(sigs).Marshal()

	// Arbitrary aggregator index for testing purposes.
	aggregatorIndex := committee[0]
	sszUint := primitives.SSZUint64(att.Data.Slot)
	sig, err := signing.ComputeDomainAndSign(beaconState, 0, &sszUint, params.BeaconConfig().DomainSelectionProof, privKeys[aggregatorIndex])
	require.NoError(t, err)
	aggregateAndProof := &ethpb.AggregateAttestationAndProof{
		SelectionProof:  sig,
		Aggregate:       att,
		AggregatorIndex: aggregatorIndex,
	}
	aggreSig, err := signing.ComputeDomainAndSign(beaconState, 0, aggregateAndProof, params.BeaconConfig().DomainAggregateAndProof, privKeys[aggregatorIndex])
	require.NoError(t, err)

	require.NoError(t, beaconState.SetGenesisTime(time.Now()))

	chain := &mock.ChainService{Genesis: time.Now(),
		DB:    db,
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Root:  aggregateAndProof.Aggregate.Data.BeaconBlockRoot,
			Epoch: 0,
		}}
	ctx, cancel := context.WithCancel(t.Context())
	r := &Service{
		ctx: ctx,
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain:    chain,
			clock:    startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attPool:  attestations.NewPool(),
		},
		blkRootToPendingAtts:           make(map[[32]byte][]any),
		seenAggregatedAttestationCache: lruwrpr.New(10),
		signatureChan:                  make(chan *signatureVerifier, verifierLimit),
	}
	go r.verifierRoutine()
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, r.cfg.beaconDB.SaveState(t.Context(), s, root))

	require.NoError(t, r.cfg.beaconDB.SaveState(t.Context(), s, root))

	r.blkRootToPendingAtts[root] = []any{&ethpb.SignedAggregateAttestationAndProof{Message: aggregateAndProof, Signature: aggreSig}}
	require.NoError(t, r.processPendingAttsForBlock(t.Context(), root))

	assert.Equal(t, 1, len(r.cfg.attPool.AggregatedAttestations()), "Did not save aggregated att")
	assert.DeepEqual(t, att, r.cfg.attPool.AggregatedAttestations()[0], "Incorrect saved att")
	atts := r.cfg.attPool.UnaggregatedAttestations()
	assert.Equal(t, 0, len(atts), "Did save aggregated att")
	require.LogsContain(t, hook, "Verified and saved pending attestations to pool")
	cancel()
}

func TestProcessPendingAtts_HasBlockSaveAggregatedAttElectra(t *testing.T) {
	hook := logTest.NewGlobal()
	db := dbtest.SetupDB(t)
	p1 := p2ptest.NewTestP2P(t)
	validators := uint64(256)

	beaconState, privKeys := util.DeterministicGenesisState(t, validators)

	sb := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, sb)
	root, err := sb.Block.HashTreeRoot()
	require.NoError(t, err)

	committeeBits := primitives.NewAttestationCommitteeBits()
	committeeBits.SetBitAt(0, true)
	aggBits := bitfield.NewBitlist(validators / uint64(params.BeaconConfig().SlotsPerEpoch))
	aggBits.SetBitAt(0, true)
	aggBits.SetBitAt(1, true)
	att := &ethpb.AttestationElectra{
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
		},
		CommitteeBits:   committeeBits,
		AggregationBits: aggBits,
	}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.GetCommitteeIndex())
	assert.NoError(t, err)
	attestingIndices, err := attestation.AttestingIndices(att, committee)
	require.NoError(t, err)
	attesterDomain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	require.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	sigs := make([]bls.Signature, len(attestingIndices))
	for i, indice := range attestingIndices {
		sig := privKeys[indice].Sign(hashTreeRoot[:])
		sigs[i] = sig
	}
	att.Signature = bls.AggregateSignatures(sigs).Marshal()

	// Arbitrary aggregator index for testing purposes.
	aggregatorIndex := committee[0]
	sszUint := primitives.SSZUint64(att.Data.Slot)
	sig, err := signing.ComputeDomainAndSign(beaconState, 0, &sszUint, params.BeaconConfig().DomainSelectionProof, privKeys[aggregatorIndex])
	require.NoError(t, err)
	aggregateAndProof := &ethpb.AggregateAttestationAndProofElectra{
		SelectionProof:  sig,
		Aggregate:       att,
		AggregatorIndex: aggregatorIndex,
	}
	aggreSig, err := signing.ComputeDomainAndSign(beaconState, 0, aggregateAndProof, params.BeaconConfig().DomainAggregateAndProof, privKeys[aggregatorIndex])
	require.NoError(t, err)

	require.NoError(t, beaconState.SetGenesisTime(time.Now()))

	chain := &mock.ChainService{Genesis: time.Now(),
		DB:    db,
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Root:  aggregateAndProof.Aggregate.Data.BeaconBlockRoot,
			Epoch: 0,
		}}
	ctx, cancel := context.WithCancel(t.Context())
	r := &Service{
		ctx: ctx,
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain:    chain,
			clock:    startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attPool:  attestations.NewPool(),
		},
		blkRootToPendingAtts:           make(map[[32]byte][]any),
		seenAggregatedAttestationCache: lruwrpr.New(10),
		signatureChan:                  make(chan *signatureVerifier, verifierLimit),
	}
	go r.verifierRoutine()
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, r.cfg.beaconDB.SaveState(t.Context(), s, root))

	r.blkRootToPendingAtts[root] = []any{&ethpb.SignedAggregateAttestationAndProofElectra{Message: aggregateAndProof, Signature: aggreSig}}
	require.NoError(t, r.processPendingAttsForBlock(t.Context(), root))

	assert.Equal(t, 1, len(r.cfg.attPool.AggregatedAttestations()), "Did not save aggregated att")
	assert.DeepEqual(t, att, r.cfg.attPool.AggregatedAttestations()[0], "Incorrect saved att")
	atts := r.cfg.attPool.UnaggregatedAttestations()
	assert.Equal(t, 0, len(atts), "Did save aggregated att")
	require.LogsContain(t, hook, "Verified and saved pending attestations to pool")
	cancel()
}

func TestProcessPendingAtts_BlockNotInForkChoice(t *testing.T) {
	hook := logTest.NewGlobal()
	db := dbtest.SetupDB(t)
	p1 := p2ptest.NewTestP2P(t)
	validators := uint64(256)

	beaconState, privKeys := util.DeterministicGenesisState(t, validators)

	sb := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, sb)
	root, err := sb.Block.HashTreeRoot()
	require.NoError(t, err)

	aggBits := bitfield.NewBitlist(8)
	aggBits.SetBitAt(1, true)
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
		},
		AggregationBits: aggBits,
	}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.Data.CommitteeIndex)
	assert.NoError(t, err)
	attestingIndices, err := attestation.AttestingIndices(att, committee)
	require.NoError(t, err)
	attesterDomain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	require.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	for _, i := range attestingIndices {
		att.Signature = privKeys[i].Sign(hashTreeRoot[:]).Marshal()
	}

	aggregateAndProof := &ethpb.AggregateAttestationAndProof{
		Aggregate: att,
	}

	require.NoError(t, beaconState.SetGenesisTime(time.Now()))

	// Mock chain service that returns false for InForkchoice
	chain := &mock.ChainService{Genesis: time.Now(),
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Root:  aggregateAndProof.Aggregate.Data.BeaconBlockRoot,
			Epoch: 0,
		},
		// Set NotFinalized to true so InForkchoice returns false
		NotFinalized: true,
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := &Service{
		ctx: ctx,
		cfg: &config{
			p2p:      p1,
			beaconDB: db,
			chain:    chain,
			clock:    startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attPool:  attestations.NewPool(),
		},
		blkRootToPendingAtts: make(map[[32]byte][]any),
	}

	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, r.cfg.beaconDB.SaveState(t.Context(), s, root))

	// Add pending attestation
	r.blkRootToPendingAtts[root] = []any{&ethpb.SignedAggregateAttestationAndProof{Message: aggregateAndProof}}

	// Process pending attestations - should return error because block is not in fork choice
	require.ErrorContains(t, "could not process unknown block root", r.processPendingAttsForBlock(t.Context(), root))

	// Verify attestations were not processed (should still be pending)
	assert.Equal(t, 1, len(r.blkRootToPendingAtts[root]), "Attestations should still be pending")
	assert.Equal(t, 0, len(r.cfg.attPool.UnaggregatedAttestations()), "Should not save attestation when block not in fork choice")
	assert.Equal(t, 0, len(r.cfg.attPool.AggregatedAttestations()), "Should not save attestation when block not in fork choice")
	require.LogsDoNotContain(t, hook, "Verified and saved pending attestations to pool")
}

func TestPruneOldPendingAtts(t *testing.T) {
	s := &Service{
		blkRootToPendingAtts: make(map[[32]byte][]any),
		pendingAttSenders:    make(map[[32]byte]map[peer.ID]bool),
	}

	// 100 Attestations per block root.
	r1 := [32]byte{'A'}
	r2 := [32]byte{'B'}
	r3 := [32]byte{'C'}

	for i := range primitives.Slot(100) {
		s.savePendingAtt("p", &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: i, BeaconBlockRoot: r1[:]}})
		s.savePendingAtt("p", &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: i, BeaconBlockRoot: r2[:]}})
		s.savePendingAtt("p", &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: i, BeaconBlockRoot: r3[:]}})
	}

	assert.Equal(t, 100, len(s.blkRootToPendingAtts[r1]), "Did not save pending atts")
	assert.Equal(t, 100, len(s.blkRootToPendingAtts[r2]), "Did not save pending atts")
	assert.Equal(t, 100, len(s.blkRootToPendingAtts[r3]), "Did not save pending atts")

	// Set current slot to 50, it should prune 19 attestations. (50 - 31)
	s.pruneOldPendingAtts(t.Context(), 50)
	assert.Equal(t, 81, len(s.blkRootToPendingAtts[r1]), "Did not delete pending atts")
	assert.Equal(t, 81, len(s.blkRootToPendingAtts[r2]), "Did not delete pending atts")
	assert.Equal(t, 81, len(s.blkRootToPendingAtts[r3]), "Did not delete pending atts")

	// Set current slot to 100 + slot_duration, it should prune all the attestations.
	s.pruneOldPendingAtts(t.Context(), 100+params.BeaconConfig().SlotsPerEpoch)
	assert.Equal(t, 0, len(s.blkRootToPendingAtts[r1]), "Did not delete pending atts")
	assert.Equal(t, 0, len(s.blkRootToPendingAtts[r2]), "Did not delete pending atts")
	assert.Equal(t, 0, len(s.blkRootToPendingAtts[r3]), "Did not delete pending atts")

	// Verify the keys are deleted.
	assert.Equal(t, 0, len(s.blkRootToPendingAtts), "Did not delete block keys")
}

func TestSavePendingAtts_NoDuplicatingAtts(t *testing.T) {
	s := &Service{
		blkRootToPendingAtts: make(map[[32]byte][]any),
		pendingAttSenders:    make(map[[32]byte]map[peer.ID]bool),
	}

	r1 := [32]byte{'A'}
	r2 := [32]byte{'B'}
	s.savePendingAtt("p", &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, BeaconBlockRoot: r1[:]}})
	s.savePendingAtt("p", &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 2, BeaconBlockRoot: r2[:]}})
	s.savePendingAtt("p", &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 2, BeaconBlockRoot: r2[:]}})

	assert.Equal(t, 1, len(s.blkRootToPendingAtts[r1]), "Did not save pending atts")
	assert.Equal(t, 1, len(s.blkRootToPendingAtts[r2]), "Did not save pending atts")
}

func TestSavePendingAtts_BeyondLimit(t *testing.T) {
	s := &Service{
		blkRootToPendingAtts: make(map[[32]byte][]any),
		pendingAttSenders:    make(map[[32]byte]map[peer.ID]bool),
	}

	for i := range pendingAttsLimit {
		s.savePendingAtt("p", &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, BeaconBlockRoot: bytesutil.Bytes32(uint64(i))}})
	}
	r1 := [32]byte(bytesutil.Bytes32(0))
	r2 := [32]byte(bytesutil.Bytes32(uint64(pendingAttsLimit) - 1))

	assert.Equal(t, 1, len(s.blkRootToPendingAtts[r1]), "Did not save pending atts")
	assert.Equal(t, 1, len(s.blkRootToPendingAtts[r2]), "Did not save pending atts")

	for i := pendingAttsLimit; i < pendingAttsLimit+20; i++ {
		s.savePendingAtt("p", &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, BeaconBlockRoot: bytesutil.Bytes32(uint64(i))}})
	}

	r1 = [32]byte(bytesutil.Bytes32(uint64(pendingAttsLimit)))
	r2 = [32]byte(bytesutil.Bytes32(uint64(pendingAttsLimit) + 10))

	assert.Equal(t, 0, len(s.blkRootToPendingAtts[r1]), "Saved pending atts")
	assert.Equal(t, 0, len(s.blkRootToPendingAtts[r2]), "Saved pending atts")
}

func TestVerifyAggregates(t *testing.T) {
	const validatorCount = 256

	beaconState, privKeys := util.DeterministicGenesisState(t, validatorCount)
	root := bytesutil.PadTo([]byte("block"), 32)
	data := &ethpb.AttestationData{
		BeaconBlockRoot: root,
		Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
		Target:          &ethpb.Checkpoint{Root: root},
	}

	committeeBits := primitives.NewAttestationCommitteeBits()
	committeeBits.SetBitAt(0, true)
	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, data.Slot, 0)
	require.NoError(t, err)

	domain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(data, domain)
	require.NoError(t, err)

	// newAggregate returns a valid aggregate of the given committee members, made by the given committee member.
	newAggregate := func(t *testing.T, aggregator int, members ...uint64) *ethpb.SignedAggregateAttestationAndProofElectra {
		bits := bitfield.NewBitlist(uint64(len(committee)))
		sigs := make([]bls.Signature, 0, len(members))
		for _, member := range members {
			bits.SetBitAt(member, true)
			sigs = append(sigs, privKeys[committee[member]].Sign(signingRoot[:]))
		}

		key := privKeys[committee[aggregator]]
		slot := primitives.SSZUint64(data.Slot)
		proof, err := signing.ComputeDomainAndSign(beaconState, 0, &slot, params.BeaconConfig().DomainSelectionProof, key)
		require.NoError(t, err)

		message := &ethpb.AggregateAttestationAndProofElectra{
			AggregatorIndex: committee[aggregator],
			SelectionProof:  proof,
			Aggregate: &ethpb.AttestationElectra{
				Data:            data,
				CommitteeBits:   committeeBits,
				AggregationBits: bits,
				Signature:       bls.AggregateSignatures(sigs).Marshal(),
			},
		}
		signature, err := signing.ComputeDomainAndSign(beaconState, 0, message, params.BeaconConfig().DomainAggregateAndProof, key)
		require.NoError(t, err)

		return &ethpb.SignedAggregateAttestationAndProofElectra{Message: message, Signature: signature}
	}

	// withWrongSignature returns an aggregate with a well-formed signature that does not match its message.
	withWrongSignature := func(aggregate *ethpb.SignedAggregateAttestationAndProofElectra) *ethpb.SignedAggregateAttestationAndProofElectra {
		aggregate.Signature = aggregate.Message.SelectionProof
		return aggregate
	}

	// The signature channel is nil: using the shared batch verifier would block forever.
	service := &Service{cfg: &config{chain: &mock.ChainService{State: beaconState}}}

	t.Run("no aggregates", func(t *testing.T) {
		require.Equal(t, 0, len(service.verifyAggregates(t.Context(), nil)))
	})

	t.Run("all valid", func(t *testing.T) {
		first, second, third := newAggregate(t, 0, 0, 1), newAggregate(t, 1, 1, 2), newAggregate(t, 2, 2, 3)

		got := service.verifyAggregates(t.Context(), []ethpb.SignedAggregateAttAndProof{first, second, third})
		require.DeepEqual(t, []ethpb.SignedAggregateAttAndProof{first, second, third}, got)
	})

	t.Run("duplicates of a valid aggregate are dropped", func(t *testing.T) {
		first, duplicate, second := newAggregate(t, 0, 0, 1), newAggregate(t, 1, 0, 1), newAggregate(t, 2, 2, 3)

		got := service.verifyAggregates(t.Context(), []ethpb.SignedAggregateAttAndProof{first, duplicate, second})
		require.DeepEqual(t, []ethpb.SignedAggregateAttAndProof{first, second}, got)
	})

	t.Run("duplicate replaces an aggregate with an invalid signature", func(t *testing.T) {
		invalid, stillInvalid := withWrongSignature(newAggregate(t, 0, 0, 1)), withWrongSignature(newAggregate(t, 1, 0, 1))
		valid, unneeded := newAggregate(t, 2, 0, 1), newAggregate(t, 3, 0, 1)

		got := service.verifyAggregates(t.Context(), []ethpb.SignedAggregateAttAndProof{invalid, stillInvalid, valid, unneeded})
		require.DeepEqual(t, []ethpb.SignedAggregateAttAndProof{valid}, got)
	})

	t.Run("invalid signatures do not discard the valid aggregates", func(t *testing.T) {
		malformed := newAggregate(t, 3, 3, 4)
		malformed.Signature = bytesutil.PadTo([]byte("malformed"), fieldparams.BLSSignatureLength)
		wrongAttestation := newAggregate(t, 4, 4, 5)
		wrongAttestation.Message.Aggregate.Signature = wrongAttestation.Message.SelectionProof

		first, second, third := newAggregate(t, 0, 0, 1), newAggregate(t, 1, 1, 2), newAggregate(t, 2, 2, 3)
		aggregates := []ethpb.SignedAggregateAttAndProof{first, malformed, second, wrongAttestation, third, withWrongSignature(newAggregate(t, 5, 5, 6))}

		got := service.verifyAggregates(t.Context(), aggregates)
		require.DeepEqual(t, []ethpb.SignedAggregateAttAndProof{first, second, third}, got)
	})

	t.Run("aggregate failing another check is dropped", func(t *testing.T) {
		valid, wrongLength := newAggregate(t, 0, 0, 1), newAggregate(t, 1, 1, 2)
		wrongLength.Message.Aggregate.AggregationBits = bitfield.NewBitlist(uint64(len(committee)) + 1)

		got := service.verifyAggregates(t.Context(), []ethpb.SignedAggregateAttAndProof{wrongLength, valid})
		require.DeepEqual(t, []ethpb.SignedAggregateAttAndProof{valid}, got)
	})
}

// BenchmarkProcessAttestations_Aggregates measures the processing of the aggregates queued for a block.
func BenchmarkProcessAttestations_Aggregates(b *testing.B) {
	const (
		committeeCount = 64
		committeeSize  = 32
		maxAggregates  = 4000
	)

	params.SetupTestConfigCleanup(b)
	beaconConfig := params.BeaconConfig().Copy()
	beaconConfig.TargetCommitteeSize = committeeSize
	params.OverrideBeaconConfig(beaconConfig)

	helpers.ClearCache()
	b.Cleanup(helpers.ClearCache)

	validatorCount := uint64(committeeCount*committeeSize) * uint64(beaconConfig.SlotsPerEpoch)
	privKeys, pubKeys, err := interop.DeterministicallyGenerateKeys(0, validatorCount)
	require.NoError(b, err)

	validators, balances := make([]*ethpb.Validator, 0, validatorCount), make([]uint64, 0, validatorCount)
	for _, pubKey := range pubKeys {
		validators = append(validators, &ethpb.Validator{
			PublicKey:             pubKey.Marshal(),
			WithdrawalCredentials: make([]byte, 32),
			EffectiveBalance:      beaconConfig.MaxEffectiveBalance,
			ExitEpoch:             beaconConfig.FarFutureEpoch,
			WithdrawableEpoch:     beaconConfig.FarFutureEpoch,
		})
		balances = append(balances, beaconConfig.MaxEffectiveBalance)
	}

	beaconState, err := util.NewBeaconState()
	require.NoError(b, err)
	require.NoError(b, beaconState.SetValidators(validators))
	require.NoError(b, beaconState.SetBalances(balances))

	// The active validator count is not cached for a state at the genesis slot.
	require.NoError(b, beaconState.SetSlot(1))
	require.NoError(b, helpers.UpdateCommitteeCache(b.Context(), beaconState, 0))

	root := bytesutil.PadTo([]byte("block"), 32)
	data := &ethpb.AttestationData{
		Slot:            beaconState.Slot(),
		BeaconBlockRoot: root,
		Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
		Target:          &ethpb.Checkpoint{Root: root},
	}
	slot := primitives.SSZUint64(data.Slot)

	type committeeData struct {
		signatures     []bls.Signature // attestation signature of each member
		aggregator     primitives.ValidatorIndex
		selectionProof []byte
	}

	committees := make([]committeeData, 0, committeeCount)
	for i := range primitives.CommitteeIndex(committeeCount) {
		members, err := helpers.BeaconCommitteeFromState(b.Context(), beaconState, data.Slot, i)
		require.NoError(b, err)
		require.Equal(b, committeeSize, len(members))

		committee := committeeData{signatures: make([]bls.Signature, 0, committeeSize)}
		for _, member := range members {
			signature, err := signing.ComputeDomainAndSign(beaconState, 0, data, beaconConfig.DomainBeaconAttester, privKeys[member])
			require.NoError(b, err)
			sig, err := bls.SignatureFromBytes(signature)
			require.NoError(b, err)
			committee.signatures = append(committee.signatures, sig)

			// Only some members of the committee are aggregators.
			proof, err := signing.ComputeDomainAndSign(beaconState, 0, &slot, beaconConfig.DomainSelectionProof, privKeys[member])
			require.NoError(b, err)
			isAggregator, err := helpers.IsAggregator(committeeSize, proof)
			require.NoError(b, err)
			if isAggregator {
				committee.aggregator, committee.selectionProof = member, proof
			}
		}

		require.NotNil(b, committee.selectionProof)
		committees = append(committees, committee)
	}

	// Each aggregate misses a different pair of members of its committee.
	aggregates := make([]*ethpb.SignedAggregateAttestationAndProofElectra, 0, maxAggregates)
	for i := range maxAggregates {
		committeeIndex, pair := i%committeeCount, i/committeeCount
		firstMissing := pair % committeeSize
		secondMissing := (firstMissing + 1 + pair/committeeSize) % committeeSize
		committee := committees[committeeIndex]

		committeeBits := primitives.NewAttestationCommitteeBits()
		committeeBits.SetBitAt(uint64(committeeIndex), true)

		bits, sigs := bitfield.NewBitlist(committeeSize), make([]bls.Signature, 0, committeeSize)
		for member, sig := range committee.signatures {
			if member == firstMissing || member == secondMissing {
				continue
			}

			bits.SetBitAt(uint64(member), true)
			sigs = append(sigs, sig)
		}

		message := &ethpb.AggregateAttestationAndProofElectra{
			AggregatorIndex: committee.aggregator,
			SelectionProof:  committee.selectionProof,
			Aggregate: &ethpb.AttestationElectra{
				Data:            data,
				CommitteeBits:   committeeBits,
				AggregationBits: bits,
				Signature:       bls.AggregateSignatures(sigs).Marshal(),
			},
		}

		signature, err := signing.ComputeDomainAndSign(beaconState, 0, message, beaconConfig.DomainAggregateAndProof, privKeys[committee.aggregator])
		require.NoError(b, err)

		aggregates = append(aggregates, &ethpb.SignedAggregateAttestationAndProofElectra{Message: message, Signature: signature})
	}

	for _, tc := range []struct{ count, invalid int }{
		{count: 1000}, {count: 2000}, {count: maxAggregates}, {count: 2000, invalid: 20},
	} {
		b.Run(fmt.Sprintf("aggregates=%d/invalid=%d", tc.count, tc.invalid), func(b *testing.B) {
			attestationsToProcess := make([]any, 0, tc.count)
			for i, aggregate := range aggregates[:tc.count] {
				// Spread the invalid aggregates evenly.
				if tc.invalid > 0 && i%(tc.count/tc.invalid) == 0 {
					aggregate = &ethpb.SignedAggregateAttestationAndProofElectra{Message: aggregate.Message, Signature: aggregate.Message.SelectionProof}
				}
				attestationsToProcess = append(attestationsToProcess, aggregate)
			}

			service := &Service{
				ctx:                            b.Context(),
				cfg:                            &config{chain: &mock.ChainService{State: beaconState}, p2p: p2ptest.NewFuzzTestP2P(), batchVerifierLimit: verifierLimit},
				signatureChan:                  make(chan *signatureVerifier, verifierLimit),
				seenAggregatedAttestationCache: lruwrpr.New(tc.count),
			}
			go service.verifierRoutine()

			for b.Loop() {
				service.cfg.attPool = attestations.NewPool()
				service.processAttestations(b.Context(), attestationsToProcess)
				require.Equal(b, tc.count-tc.invalid, len(service.cfg.attPool.AggregatedAttestations()))
			}
		})
	}
}

func Test_aggregatesHaveSameAttesters(t *testing.T) {
	t.Run("equal", func(t *testing.T) {
		a := &ethpb.SignedAggregateAttestationAndProof{
			Message: &ethpb.AggregateAttestationAndProof{
				Aggregate: &ethpb.Attestation{
					Data: &ethpb.AttestationData{
						Slot:           1,
						CommitteeIndex: 1,
					},
					AggregationBits: bitfield.Bitlist{0b1111},
				}}}
		b := &ethpb.SignedAggregateAttestationAndProof{
			Message: &ethpb.AggregateAttestationAndProof{
				Aggregate: &ethpb.Attestation{
					Data: &ethpb.AttestationData{
						Slot:           1,
						CommitteeIndex: 1,
					},
					AggregationBits: bitfield.Bitlist{0b1111},
				}}}
		assert.Equal(t, true, aggregatesHaveSameAttesters(a, b, includeAggregatorIndex))
	})
	t.Run("different version", func(t *testing.T) {
		a := &ethpb.SignedAggregateAttestationAndProof{Message: &ethpb.AggregateAttestationAndProof{AggregatorIndex: 1}}
		b := &ethpb.SignedAggregateAttestationAndProofElectra{Message: &ethpb.AggregateAttestationAndProofElectra{AggregatorIndex: 1}}
		assert.Equal(t, false, aggregatesHaveSameAttesters(a, b, includeAggregatorIndex))
	})
	t.Run("different aggregator index", func(t *testing.T) {
		a := &ethpb.SignedAggregateAttestationAndProof{Message: &ethpb.AggregateAttestationAndProof{AggregatorIndex: 1}}
		b := &ethpb.SignedAggregateAttestationAndProof{Message: &ethpb.AggregateAttestationAndProof{AggregatorIndex: 2}}
		assert.Equal(t, false, aggregatesHaveSameAttesters(a, b, includeAggregatorIndex))
	})
	t.Run("different slot", func(t *testing.T) {
		a := &ethpb.SignedAggregateAttestationAndProof{
			Message: &ethpb.AggregateAttestationAndProof{
				Aggregate: &ethpb.Attestation{
					Data: &ethpb.AttestationData{
						Slot:           1,
						CommitteeIndex: 1,
					},
					AggregationBits: bitfield.Bitlist{0b1111},
				}}}
		b := &ethpb.SignedAggregateAttestationAndProof{
			Message: &ethpb.AggregateAttestationAndProof{
				Aggregate: &ethpb.Attestation{
					Data: &ethpb.AttestationData{
						Slot:           2,
						CommitteeIndex: 1,
					},
					AggregationBits: bitfield.Bitlist{0b1111},
				}}}
		assert.Equal(t, false, aggregatesHaveSameAttesters(a, b, includeAggregatorIndex))
	})
	t.Run("different committee index", func(t *testing.T) {
		a := &ethpb.SignedAggregateAttestationAndProof{
			Message: &ethpb.AggregateAttestationAndProof{
				Aggregate: &ethpb.Attestation{
					Data: &ethpb.AttestationData{
						Slot:           1,
						CommitteeIndex: 1,
					},
					AggregationBits: bitfield.Bitlist{0b1111},
				}}}
		b := &ethpb.SignedAggregateAttestationAndProof{
			Message: &ethpb.AggregateAttestationAndProof{
				Aggregate: &ethpb.Attestation{
					Data: &ethpb.AttestationData{
						Slot:           1,
						CommitteeIndex: 2,
					},
					AggregationBits: bitfield.Bitlist{0b1111},
				}}}
		assert.Equal(t, false, aggregatesHaveSameAttesters(a, b, includeAggregatorIndex))
	})
	t.Run("different aggregation bits", func(t *testing.T) {
		a := &ethpb.SignedAggregateAttestationAndProof{
			Message: &ethpb.AggregateAttestationAndProof{
				Aggregate: &ethpb.Attestation{
					Data: &ethpb.AttestationData{
						Slot:           1,
						CommitteeIndex: 1,
					},
					AggregationBits: bitfield.Bitlist{0b1111},
				}}}
		b := &ethpb.SignedAggregateAttestationAndProof{
			Message: &ethpb.AggregateAttestationAndProof{
				Aggregate: &ethpb.Attestation{
					Data: &ethpb.AttestationData{
						Slot:           1,
						CommitteeIndex: 1,
					},
					AggregationBits: bitfield.Bitlist{0b1000},
				}}}
		assert.Equal(t, false, aggregatesHaveSameAttesters(a, b, includeAggregatorIndex))
	})
	t.Run("different aggregator index should be equal while ignoring aggregator index", func(t *testing.T) {
		a := &ethpb.SignedAggregateAttestationAndProof{
			Message: &ethpb.AggregateAttestationAndProof{
				AggregatorIndex: 1,
				Aggregate: &ethpb.Attestation{
					Data: &ethpb.AttestationData{
						Slot:           1,
						CommitteeIndex: 1,
					},
					AggregationBits: bitfield.Bitlist{0b1111},
				}}}
		b := &ethpb.SignedAggregateAttestationAndProof{
			Message: &ethpb.AggregateAttestationAndProof{
				AggregatorIndex: 2,
				Aggregate: &ethpb.Attestation{
					Data: &ethpb.AttestationData{
						Slot:           1,
						CommitteeIndex: 1,
					},
					AggregationBits: bitfield.Bitlist{0b1111},
				}}}
		assert.Equal(t, true, aggregatesHaveSameAttesters(a, b, ignoreAggregatorIndex))
	})
}

func Test_attsHaveSameAttesters(t *testing.T) {
	t.Run("equal Phase0", func(t *testing.T) {
		a := &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, CommitteeIndex: 1}, AggregationBits: bitfield.Bitlist{0b1111}}
		b := &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, CommitteeIndex: 1}, AggregationBits: bitfield.Bitlist{0b1111}}
		assert.Equal(t, true, attsHaveSameAttesters(a, b))
	})
	t.Run("equal Electra", func(t *testing.T) {
		a := &ethpb.SingleAttestation{Data: &ethpb.AttestationData{Slot: 1}, AttesterIndex: 1}
		b := &ethpb.SingleAttestation{Data: &ethpb.AttestationData{Slot: 1}, AttesterIndex: 1}
		assert.Equal(t, true, attsHaveSameAttesters(a, b))
	})
	t.Run("different version", func(t *testing.T) {
		a := &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, CommitteeIndex: 1}, AggregationBits: bitfield.Bitlist{0b1111}}
		b := &ethpb.SingleAttestation{Data: &ethpb.AttestationData{Slot: 1}, AttesterIndex: 1}
		assert.Equal(t, false, attsHaveSameAttesters(a, b))
	})
	t.Run("different slot", func(t *testing.T) {
		a := &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, CommitteeIndex: 1}, AggregationBits: bitfield.Bitlist{0b1111}}
		b := &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 2, CommitteeIndex: 1}, AggregationBits: bitfield.Bitlist{0b1111}}
		assert.Equal(t, false, attsHaveSameAttesters(a, b))
	})
	t.Run("different committee index", func(t *testing.T) {
		a := &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, CommitteeIndex: 1}, AggregationBits: bitfield.Bitlist{0b1111}}
		b := &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, CommitteeIndex: 2}, AggregationBits: bitfield.Bitlist{0b1111}}
		assert.Equal(t, false, attsHaveSameAttesters(a, b))
	})
	t.Run("different aggregation bits", func(t *testing.T) {
		a := &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, CommitteeIndex: 1}, AggregationBits: bitfield.Bitlist{0b1111}}
		b := &ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 1, CommitteeIndex: 1}, AggregationBits: bitfield.Bitlist{0b1000}}
		assert.Equal(t, false, attsHaveSameAttesters(a, b))
	})
	t.Run("different attester index", func(t *testing.T) {
		a := &ethpb.SingleAttestation{Data: &ethpb.AttestationData{Slot: 1}, AttesterIndex: 1}
		b := &ethpb.SingleAttestation{Data: &ethpb.AttestationData{Slot: 1}, AttesterIndex: 2}
		assert.Equal(t, false, attsHaveSameAttesters(a, b))
	})
}

func TestSavePendingAtts_RecordsSenders(t *testing.T) {
	s := &Service{
		blkRootToPendingAtts: make(map[[32]byte][]any),
		pendingAttSenders:    make(map[[32]byte]map[peer.ID]bool),
	}
	root := [32]byte{'A'}
	want := make(map[peer.ID]bool)
	for i := range 10 {
		pid := peer.ID(fmt.Sprintf("peer-%d", i))
		s.savePendingAtt(pid, pendingAttFor(root, primitives.Slot(i)))
		// A second attestation from the same peer does not change anything.
		s.savePendingAtt(pid, pendingAttFor(root, primitives.Slot(100+i)))
		want[pid] = true
	}
	require.DeepEqual(t, want, s.pendingAttSenders[root])

	// Pruning the attestations drops the senders with them.
	s.pruneOldPendingAtts(t.Context(), 200+params.BeaconConfig().SlotsPerEpoch)
	require.Equal(t, 0, len(s.pendingAttSenders))
}
