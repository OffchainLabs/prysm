package sync

import (
	"context"
	"fmt"
	"io"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/protocol"
	"github.com/pkg/errors"

	chainMock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	testDB "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	mockExecution "github.com/OffchainLabs/prysm/v7/beacon-chain/execution/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	p2ptypes "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	leakybucket "github.com/OffchainLabs/prysm/v7/container/leaky-bucket"
	engpb "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	pb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

// testSignedEnvelope creates a SignedExecutionPayloadEnvelope that is valid for SSZ
// encoding. All fixed-size byte fields are zero-filled to the required length.
func testSignedEnvelope(slot primitives.Slot, beaconBlockRoot []byte) *pb.SignedExecutionPayloadEnvelope {
	root := make([]byte, 32)
	copy(root, beaconBlockRoot)
	return &pb.SignedExecutionPayloadEnvelope{
		Message: &pb.ExecutionPayloadEnvelope{
			Payload: &engpb.ExecutionPayloadGloas{
				ParentHash:    make([]byte, 32),
				FeeRecipient:  make([]byte, 20),
				StateRoot:     make([]byte, 32),
				ReceiptsRoot:  make([]byte, 32),
				LogsBloom:     make([]byte, 256),
				PrevRandao:    make([]byte, 32),
				BaseFeePerGas: make([]byte, 32),
				BlockHash:     root,
				SlotNumber:    slot,
			},
			ExecutionRequests:     &engpb.ExecutionRequestsGloas{},
			BeaconBlockRoot:       root,
			ParentBeaconBlockRoot: make([]byte, 32),
		},
		Signature: make([]byte, 96),
	}
}

func TestValidateEnvelopesByRange(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 10
	cfg.MaxRequestPayloads = 128
	params.OverrideBeaconConfig(cfg)

	gloasStart := util.SlotAtEpoch(t, params.BeaconConfig().GloasForkEpoch)

	maxUint := primitives.Slot(math.MaxUint64)

	tests := []struct {
		name       string
		req        *pb.ExecutionPayloadEnvelopesByRangeRequest
		current    primitives.Slot
		expectErr  bool
		expectedRP *rangeParams
	}{
		{
			name:      "zero count returns error",
			req:       &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 100, Count: 0},
			current:   200,
			expectErr: true,
		},
		{
			name:      "overflow start plus count minus one",
			req:       &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: maxUint - 5, Count: 10},
			current:   maxUint,
			expectErr: true,
		},
		{
			name:       "start after current returns empty rangeParams",
			req:        &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 500, Count: 10},
			current:    400,
			expectedRP: &rangeParams{start: 400, end: 400, size: 0},
		},
		{
			name:       "normal range within limits",
			req:        &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: gloasStart + 10, Count: 20},
			current:    gloasStart + 100,
			expectedRP: &rangeParams{start: gloasStart + 10, end: gloasStart + 29, size: 20},
		},
		{
			// StartSlot is 10 before gloasStart; after clamping start to gloasStart the
			// original end (gloasStart-10+50-1 = gloasStart+39) is still valid.
			name:       "start partially before Gloas clamped to Gloas fork start",
			req:        &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: gloasStart - 10, Count: 50},
			current:    gloasStart + 200,
			expectedRP: &rangeParams{start: gloasStart, end: gloasStart + 39, size: 50},
		},
		{
			name:       "end clamped to current slot",
			req:        &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: gloasStart, Count: 500},
			current:    gloasStart + 10,
			expectedRP: &rangeParams{start: gloasStart, end: gloasStart + 10, size: 128},
		},
		{
			name:       "count capped at MaxRequestPayloads",
			req:        &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: gloasStart, Count: 1000},
			current:    gloasStart + 2000,
			expectedRP: &rangeParams{start: gloasStart, end: gloasStart + 999, size: 128},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rp, err := validateEnvelopesByRange(tc.req, tc.current)
			if tc.expectErr {
				require.NotNil(t, err)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, tc.expectedRP)
			assert.Equal(t, tc.expectedRP.start, rp.start)
			assert.Equal(t, tc.expectedRP.end, rp.end)
			assert.Equal(t, tc.expectedRP.size, rp.size)
		})
	}
}

func TestValidateExecutionPayloadEnvelopeByRangeResponseRange(t *testing.T) {
	t.Run("count overflowing end slot", func(t *testing.T) {
		req := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 5, Count: math.MaxUint64}

		slot, _, err := validateExecutionPayloadEnvelopeByRangeResponse(wrapEnvelope(t, testSignedEnvelope(7, make([]byte, 32))), req, 0, nil, false)
		require.NoError(t, err)
		assert.Equal(t, primitives.Slot(7), slot)

		_, _, err = validateExecutionPayloadEnvelopeByRangeResponse(wrapEnvelope(t, testSignedEnvelope(4, make([]byte, 32))), req, 0, nil, false)
		require.ErrorIs(t, err, ErrInvalidFetchedData)
	})

	t.Run("slot at end of range", func(t *testing.T) {
		req := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 5, Count: 2}

		_, _, err := validateExecutionPayloadEnvelopeByRangeResponse(wrapEnvelope(t, testSignedEnvelope(6, make([]byte, 32))), req, 0, nil, false)
		require.NoError(t, err)

		_, _, err = validateExecutionPayloadEnvelopeByRangeResponse(wrapEnvelope(t, testSignedEnvelope(7, make([]byte, 32))), req, 0, nil, false)
		require.ErrorIs(t, err, ErrInvalidFetchedData)
	})
}

// ---------------------------------------------------------------------------
// executionPayloadEnvelopesByRangeRPCHandler (server handler)
// ---------------------------------------------------------------------------

func TestExecutionPayloadEnvelopesByRangeRPCHandler(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.MaxRequestPayloads = 128
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()

	ctx := context.Background()
	topicFmt := fmt.Sprintf("%s/ssz_snappy", p2p.RPCExecutionPayloadEnvelopesByRangeTopicV1)

	ctxMap, err := ContextByteVersionsForValRoot(params.BeaconConfig().GenesisValidatorsRoot)
	require.NoError(t, err)

	t.Run("wrong message type", func(t *testing.T) {
		slot := primitives.Slot(100)
		localP2P, remoteP2P := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
		pid := protocol.ID(topicFmt)
		clock2 := startup.NewClock(time.Now(), params.BeaconConfig().GenesisValidatorsRoot, startup.WithSlotAsNow(slot))
		svc2 := &Service{
			cfg:         &config{p2p: localP2P, chain: &chainMock.ChainService{Slot: &slot}, clock: clock2},
			rateLimiter: newRateLimiter(localP2P),
		}
		// Install a no-op handler so the stream can be opened.
		remoteP2P.BHost.SetStreamHandler(pid, func(s network.Stream) { _ = s.Reset() })
		localP2P.Connect(remoteP2P)
		stream, sErr := localP2P.BHost.NewStream(ctx, remoteP2P.BHost.ID(), pid)
		require.NoError(t, sErr)
		herr := svc2.executionPayloadEnvelopesByRangeRPCHandler(ctx, "not-a-request", stream)
		require.ErrorContains(t, "message is not type", herr)
	})

	t.Run("invalid request count=0", func(t *testing.T) {
		slot := primitives.Slot(100)
		localP2P, remoteP2P := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
		protocolID := protocol.ID(topicFmt)

		clock := startup.NewClock(time.Now(), params.BeaconConfig().GenesisValidatorsRoot, startup.WithSlotAsNow(slot))
		svc := &Service{
			cfg: &config{
				p2p:   localP2P,
				chain: &chainMock.ChainService{Slot: &slot},
				clock: clock,
			},
			rateLimiter: newRateLimiter(localP2P),
		}

		var wg sync.WaitGroup
		wg.Add(1)
		remoteP2P.BHost.SetStreamHandler(protocolID, func(stream network.Stream) {
			defer wg.Done()
			code, _, readErr := readStatusCodeNoDeadline(stream, localP2P.Encoding())
			assert.NoError(t, readErr)
			assert.Equal(t, responseCodeInvalidRequest, code)
		})

		localP2P.Connect(remoteP2P)
		stream, streamErr := localP2P.BHost.NewStream(ctx, remoteP2P.BHost.ID(), protocolID)
		require.NoError(t, streamErr)

		msg := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 10, Count: 0}
		handlerErr := svc.executionPayloadEnvelopesByRangeRPCHandler(ctx, msg, stream)
		require.NotNil(t, handlerErr)

		if util.WaitTimeout(&wg, 2*time.Second) {
			t.Fatal("timed out waiting for remote stream handler")
		}
	})

	t.Run("count above remaining budget is rate limited before reconstruction", func(t *testing.T) {
		slot := primitives.Slot(200)
		localP2P, remoteP2P := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
		protocolID := protocol.ID(topicFmt)

		clock := startup.NewClock(time.Now(), params.BeaconConfig().GenesisValidatorsRoot, startup.WithSlotAsNow(slot))
		svc := &Service{
			cfg: &config{
				p2p:   localP2P,
				chain: &chainMock.ChainService{Slot: &slot},
				clock: clock,
			},
			availableBlocker: mockBlocker{avail: true},
			rateLimiter:      newRateLimiter(localP2P),
		}
		svc.rateLimiter.limiterMap[topicFmt] = leakybucket.NewCollector(0.000001, 64, time.Second, false)

		var wg sync.WaitGroup
		wg.Add(1)
		remoteP2P.BHost.SetStreamHandler(protocolID, func(stream network.Stream) {
			defer wg.Done()
			code, _, readErr := readStatusCodeNoDeadline(stream, localP2P.Encoding())
			assert.NoError(t, readErr)
			assert.Equal(t, responseCodeInvalidRequest, code)
		})

		localP2P.Connect(remoteP2P)
		stream, streamErr := localP2P.BHost.NewStream(ctx, remoteP2P.BHost.ID(), protocolID)
		require.NoError(t, streamErr)

		msg := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 10, Count: 128}
		handlerErr := svc.executionPayloadEnvelopesByRangeRPCHandler(ctx, msg, stream)
		require.ErrorIs(t, handlerErr, p2ptypes.ErrRateLimited)

		if util.WaitTimeout(&wg, 2*time.Second) {
			t.Fatal("timed out waiting for remote stream handler")
		}
	})

	t.Run("admitted request is charged for the requested count", func(t *testing.T) {
		slot := primitives.Slot(200)
		localP2P, remoteP2P := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
		protocolID := protocol.ID(topicFmt)

		clock := startup.NewClock(time.Now(), params.BeaconConfig().GenesisValidatorsRoot, startup.WithSlotAsNow(slot))
		svc := &Service{
			cfg: &config{
				p2p:   localP2P,
				chain: &chainMock.ChainService{Slot: &slot},
				clock: clock,
			},
			availableBlocker: mockBlocker{avail: false},
			rateLimiter:      newRateLimiter(localP2P),
		}
		collector := leakybucket.NewCollector(0.000001, 64, time.Second, false)
		svc.rateLimiter.limiterMap[topicFmt] = collector

		var wg sync.WaitGroup
		wg.Add(1)
		remoteP2P.BHost.SetStreamHandler(protocolID, func(stream network.Stream) {
			defer wg.Done()
			code, _, readErr := readStatusCodeNoDeadline(stream, localP2P.Encoding())
			assert.NoError(t, readErr)
			assert.Equal(t, responseCodeResourceUnavailable, code)
		})

		localP2P.Connect(remoteP2P)
		stream, streamErr := localP2P.BHost.NewStream(ctx, remoteP2P.BHost.ID(), protocolID)
		require.NoError(t, streamErr)

		msg := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 10, Count: 64}
		require.NoError(t, svc.executionPayloadEnvelopesByRangeRPCHandler(ctx, msg, stream))
		assert.Equal(t, int64(0), collector.Remaining(remoteP2P.BHost.ID().String()))

		if util.WaitTimeout(&wg, 2*time.Second) {
			t.Fatal("timed out waiting for remote stream handler")
		}
	})

	t.Run("nominal sends chunks for saved envelopes", func(t *testing.T) {
		beaconDB := testDB.SetupDB(t)
		localP2P, remoteP2P := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
		protocolID := protocol.ID(topicFmt)

		currentSlot := primitives.Slot(50)
		clock := startup.NewClock(time.Now(), params.BeaconConfig().GenesisValidatorsRoot, startup.WithSlotAsNow(currentSlot))

		// Build blocks at slots 10, 20, 30 (in range) and slot 40 (successor).
		// Each child's bid.ParentBlockHash = parent's envelope BlockHash (= parent's root).
		blockSlots := []primitives.Slot{10, 20, 30, 40}
		roots := make([][32]byte, len(blockSlots))
		var prevRoot [32]byte

		for i, sl := range blockSlots {
			parentRoot := prevRoot
			blk := util.NewBeaconBlockGloas()
			blk.Block.Slot = sl
			copy(blk.Block.ParentRoot, parentRoot[:])
			copy(blk.Block.Body.SignedExecutionPayloadBid.Message.ParentBlockHash, parentRoot[:])
			wsb := util.SaveBlock(t, ctx, beaconDB, blk)
			htr, hErr := wsb.Block().HashTreeRoot()
			require.NoError(t, hErr)
			roots[i] = htr
			prevRoot = htr

			// Save envelopes for the in-range blocks only.
			if sl <= 30 {
				env := testSignedEnvelope(sl, htr[:])
				copy(env.Message.Payload.ParentHash, parentRoot[:])
				require.NoError(t, beaconDB.SaveExecutionPayloadEnvelope(ctx, wrapEnvelope(t, env)))
			}
		}

		mockEngine := &mockExecution.EngineClient{
			ExecutionPayloadByBlockHash: make(map[[32]byte]*engpb.ExecutionPayload, len(roots)),
			SlotByBlockHash:             make(map[[32]byte]primitives.Slot, len(roots)),
		}
		for i, root := range roots[:3] {
			mockEngine.ExecutionPayloadByBlockHash[root] = &engpb.ExecutionPayload{
				ParentHash:    make([]byte, 32),
				FeeRecipient:  make([]byte, 20),
				StateRoot:     make([]byte, 32),
				ReceiptsRoot:  make([]byte, 32),
				LogsBloom:     make([]byte, 256),
				PrevRandao:    make([]byte, 32),
				BaseFeePerGas: make([]byte, 32),
				BlockHash:     root[:],
			}
			mockEngine.SlotByBlockHash[root] = blockSlots[i]
		}

		svc := &Service{
			cfg: &config{
				p2p:                    localP2P,
				beaconDB:               beaconDB,
				chain:                  &chainMock.ChainService{},
				clock:                  clock,
				executionReconstructor: mockEngine,
			},
			availableBlocker: mockBlocker{avail: true},
			rateLimiter:      newRateLimiter(localP2P),
		}

		receivedSlots := make([]primitives.Slot, 0)
		var wg sync.WaitGroup
		wg.Add(1)
		remoteP2P.BHost.SetStreamHandler(protocolID, func(stream network.Stream) {
			defer wg.Done()
			for {
				env, readErr := readChunkedExecutionPayloadEnvelope(stream, remoteP2P.Encoding(), ctxMap)
				if errors.Is(readErr, io.EOF) {
					break
				}
				assert.NoError(t, readErr)
				if env != nil {
					receivedSlots = append(receivedSlots, envelopeMessage(t, env).Slot())
				}
			}
		})

		localP2P.Connect(remoteP2P)
		stream, streamErr := localP2P.BHost.NewStream(ctx, remoteP2P.BHost.ID(), protocolID)
		require.NoError(t, streamErr)

		// Request slots 5–35; blocks at 10, 20, 30 are in range, successor at 40.
		msg := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 5, Count: 31}
		handlerErr := svc.executionPayloadEnvelopesByRangeRPCHandler(ctx, msg, stream)
		require.NoError(t, handlerErr)

		if util.WaitTimeout(&wg, 2*time.Second) {
			t.Fatal("timed out waiting for remote stream handler")
		}

		assert.Equal(t, 3, len(receivedSlots))
		assert.Equal(t, primitives.Slot(10), receivedSlots[0])
		assert.Equal(t, primitives.Slot(20), receivedSlots[1])
		assert.Equal(t, primitives.Slot(30), receivedSlots[2])
	})

	t.Run("skips envelopes where payload was empty", func(t *testing.T) {
		beaconDB := testDB.SetupDB(t)
		localP2P, remoteP2P := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
		protocolID := protocol.ID(topicFmt)

		currentSlot := primitives.Slot(50)
		clock := startup.NewClock(time.Now(), params.BeaconConfig().GenesisValidatorsRoot, startup.WithSlotAsNow(currentSlot))

		// Build blocks at slots 10, 20, 30 (in range) and slot 40 (successor).
		// Block at slot 20 builds on EMPTY parent (bid.ParentBlockHash != slot 10's envelope BlockHash).
		// This means the backward walk from slot 40 will find slot 30 → slot 20 but NOT slot 10.
		blockSlots := []primitives.Slot{10, 20, 30, 40}
		roots := make([][32]byte, len(blockSlots))
		var prevRoot [32]byte

		for i, sl := range blockSlots {
			parentRoot := prevRoot
			blk := util.NewBeaconBlockGloas()
			blk.Block.Slot = sl
			copy(blk.Block.ParentRoot, parentRoot[:])
			if i == 1 {
				// Slot 20's bid.ParentBlockHash is zero → does NOT match slot 10's envelope BlockHash.
				// The walk will stop here (no envelope found for the zero hash).
			} else {
				copy(blk.Block.Body.SignedExecutionPayloadBid.Message.ParentBlockHash, parentRoot[:])
			}
			wsb := util.SaveBlock(t, ctx, beaconDB, blk)
			htr, hErr := wsb.Block().HashTreeRoot()
			require.NoError(t, hErr)
			roots[i] = htr
			prevRoot = htr

			if sl <= 30 {
				env := testSignedEnvelope(sl, htr[:])
				if i != 1 {
					copy(env.Message.Payload.ParentHash, parentRoot[:])
				}
				require.NoError(t, beaconDB.SaveExecutionPayloadEnvelope(ctx, wrapEnvelope(t, env)))
			}
		}

		mockEngine := &mockExecution.EngineClient{
			ExecutionPayloadByBlockHash: make(map[[32]byte]*engpb.ExecutionPayload, len(roots)),
			SlotByBlockHash:             make(map[[32]byte]primitives.Slot, len(roots)),
		}
		for i, root := range roots[:3] {
			mockEngine.ExecutionPayloadByBlockHash[root] = &engpb.ExecutionPayload{
				ParentHash:    make([]byte, 32),
				FeeRecipient:  make([]byte, 20),
				StateRoot:     make([]byte, 32),
				ReceiptsRoot:  make([]byte, 32),
				LogsBloom:     make([]byte, 256),
				PrevRandao:    make([]byte, 32),
				BaseFeePerGas: make([]byte, 32),
				BlockHash:     root[:],
			}
			mockEngine.SlotByBlockHash[root] = blockSlots[i]
		}

		svc := &Service{
			cfg: &config{
				p2p:                    localP2P,
				beaconDB:               beaconDB,
				chain:                  &chainMock.ChainService{},
				clock:                  clock,
				executionReconstructor: mockEngine,
			},
			availableBlocker: mockBlocker{avail: true},
			rateLimiter:      newRateLimiter(localP2P),
		}

		receivedSlots := make([]primitives.Slot, 0)
		var wg sync.WaitGroup
		wg.Add(1)
		remoteP2P.BHost.SetStreamHandler(protocolID, func(stream network.Stream) {
			defer wg.Done()
			for {
				env, readErr := readChunkedExecutionPayloadEnvelope(stream, remoteP2P.Encoding(), ctxMap)
				if errors.Is(readErr, io.EOF) {
					break
				}
				assert.NoError(t, readErr)
				if env != nil {
					receivedSlots = append(receivedSlots, envelopeMessage(t, env).Slot())
				}
			}
		})

		localP2P.Connect(remoteP2P)
		stream, streamErr := localP2P.BHost.NewStream(ctx, remoteP2P.BHost.ID(), protocolID)
		require.NoError(t, streamErr)

		msg := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 5, Count: 31}
		handlerErr := svc.executionPayloadEnvelopesByRangeRPCHandler(ctx, msg, stream)
		require.NoError(t, handlerErr)

		if util.WaitTimeout(&wg, 2*time.Second) {
			t.Fatal("timed out waiting for remote stream handler")
		}

		// Slot 10's envelope is NOT reachable via the backward walk (slot 20 built on empty).
		// Only slots 20 and 30 should be served.
		assert.Equal(t, 2, len(receivedSlots))
		assert.Equal(t, primitives.Slot(20), receivedSlots[0])
		assert.Equal(t, primitives.Slot(30), receivedSlots[1])
	})

	// The next two subtests exercise the head-root fallback: nothing is indexed above the
	// requested range, so the successor lookup returns the chain tip itself. The tip's own
	// envelope is served only when fork choice selects the tip's full payload variant.
	runChainTipCase := func(t *testing.T, tipIsFull bool, wantSlots []primitives.Slot) {
		beaconDB := testDB.SetupDB(t)
		localP2P, remoteP2P := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
		protocolID := protocol.ID(topicFmt)

		currentSlot := primitives.Slot(50)
		clock := startup.NewClock(time.Now(), params.BeaconConfig().GenesisValidatorsRoot, startup.WithSlotAsNow(currentSlot))

		// Payload hashes are distinct from block roots so the tip's own payload is only
		// reachable through its bid's BlockHash, never through a descendant's ParentBlockHash.
		payloadHash := func(sl primitives.Slot) [32]byte {
			var h [32]byte
			h[0] = 0xaa
			h[1] = byte(sl)
			return h
		}

		// Build blocks at slots 10, 20, 30 with nothing indexed above; slot 30 is the chain tip.
		blockSlots := []primitives.Slot{10, 20, 30}
		roots := make([][32]byte, len(blockSlots))
		var prevRoot, prevHash [32]byte

		for i, sl := range blockSlots {
			h := payloadHash(sl)
			blk := util.NewBeaconBlockGloas()
			blk.Block.Slot = sl
			copy(blk.Block.ParentRoot, prevRoot[:])
			copy(blk.Block.Body.SignedExecutionPayloadBid.Message.ParentBlockHash, prevHash[:])
			copy(blk.Block.Body.SignedExecutionPayloadBid.Message.BlockHash, h[:])
			wsb := util.SaveBlock(t, ctx, beaconDB, blk)
			htr, hErr := wsb.Block().HashTreeRoot()
			require.NoError(t, hErr)
			roots[i] = htr

			env := testSignedEnvelope(sl, htr[:])
			// Replace (not copy over) the payload block hash: the helper aliases it to BeaconBlockRoot.
			env.Message.Payload.BlockHash = h[:]
			copy(env.Message.Payload.ParentHash, prevHash[:])
			require.NoError(t, beaconDB.SaveExecutionPayloadEnvelope(ctx, wrapEnvelope(t, env)))

			prevRoot, prevHash = htr, h
		}

		headRoot := roots[len(roots)-1]
		require.NoError(t, beaconDB.SaveStateSummary(ctx, &pb.StateSummary{Slot: blockSlots[len(blockSlots)-1], Root: headRoot[:]}))
		require.NoError(t, beaconDB.SaveHeadBlockRoot(ctx, headRoot))

		mockEngine := &mockExecution.EngineClient{
			ExecutionPayloadByBlockHash: make(map[[32]byte]*engpb.ExecutionPayload, len(blockSlots)),
			SlotByBlockHash:             make(map[[32]byte]primitives.Slot, len(blockSlots)),
		}
		for _, sl := range blockSlots {
			h := payloadHash(sl)
			mockEngine.ExecutionPayloadByBlockHash[h] = &engpb.ExecutionPayload{
				ParentHash:    make([]byte, 32),
				FeeRecipient:  make([]byte, 20),
				StateRoot:     make([]byte, 32),
				ReceiptsRoot:  make([]byte, 32),
				LogsBloom:     make([]byte, 256),
				PrevRandao:    make([]byte, 32),
				BaseFeePerGas: make([]byte, 32),
				BlockHash:     h[:],
			}
			mockEngine.SlotByBlockHash[h] = sl
		}

		chain := &chainMock.ChainService{}
		if tipIsFull {
			chain.ForkchoiceRoots = map[[32]byte]bool{headRoot: true}
		}

		svc := &Service{
			cfg: &config{
				p2p:                    localP2P,
				beaconDB:               beaconDB,
				chain:                  chain,
				clock:                  clock,
				executionReconstructor: mockEngine,
			},
			availableBlocker: mockBlocker{avail: true},
			rateLimiter:      newRateLimiter(localP2P),
		}

		receivedSlots := make([]primitives.Slot, 0)
		var wg sync.WaitGroup
		wg.Add(1)
		remoteP2P.BHost.SetStreamHandler(protocolID, func(stream network.Stream) {
			defer wg.Done()
			for {
				env, readErr := readChunkedExecutionPayloadEnvelope(stream, remoteP2P.Encoding(), ctxMap)
				if errors.Is(readErr, io.EOF) {
					break
				}
				assert.NoError(t, readErr)
				if env != nil {
					receivedSlots = append(receivedSlots, envelopeMessage(t, env).Slot())
				}
			}
		})

		localP2P.Connect(remoteP2P)
		stream, streamErr := localP2P.BHost.NewStream(ctx, remoteP2P.BHost.ID(), protocolID)
		require.NoError(t, streamErr)

		// Request slots 5-35; nothing is indexed above 35, so the successor lookup falls back to the tip at 30.
		msg := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 5, Count: 31}
		handlerErr := svc.executionPayloadEnvelopesByRangeRPCHandler(ctx, msg, stream)
		require.NoError(t, handlerErr)

		if util.WaitTimeout(&wg, 2*time.Second) {
			t.Fatal("timed out waiting for remote stream handler")
		}

		require.Equal(t, len(wantSlots), len(receivedSlots))
		for i, sl := range wantSlots {
			assert.Equal(t, sl, receivedSlots[i])
		}
	}

	t.Run("serves the tip envelope when fork choice holds the tip full", func(t *testing.T) {
		runChainTipCase(t, true, []primitives.Slot{10, 20, 30})
	})

	t.Run("excludes the tip envelope when fork choice holds the tip empty", func(t *testing.T) {
		runChainTipCase(t, false, []primitives.Slot{10, 20})
	})
}

// ---------------------------------------------------------------------------
// SendExecutionPayloadEnvelopesByRangeRequest (client)
// ---------------------------------------------------------------------------

func TestSendExecutionPayloadEnvelopesByRangeRequest(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.MaxRequestPayloads = 128
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()

	topic := fmt.Sprintf("%s/ssz_snappy", p2p.RPCExecutionPayloadEnvelopesByRangeTopicV1)
	ctx := t.Context()

	// Set the clock such that the current slot is in the Gloas fork.
	s := uint64(10) * params.BeaconConfig().SecondsPerSlot
	clock := startup.NewClock(time.Now().Add(-time.Second*time.Duration(s)), params.BeaconConfig().GenesisValidatorsRoot)
	ctxMap, err := ContextByteVersionsForValRoot(clock.GenesisValidatorsRoot())
	require.NoError(t, err)

	t.Run("receives envelopes from remote peer", func(t *testing.T) {
		p1 := p2ptest.NewTestP2P(t)
		p2 := p2ptest.NewTestP2P(t)
		p1.Connect(p2)

		startSlot := primitives.Slot(5)
		count := uint64(3)

		p2.SetStreamHandler(topic, func(stream network.Stream) {
			defer func() {
				assert.NoError(t, stream.Close())
			}()
			// Read and discard the request.
			req := &pb.ExecutionPayloadEnvelopesByRangeRequest{}
			assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, req))

			// Write one envelope per slot.
			for i := range count {
				sl := startSlot + primitives.Slot(i)
				env := testSignedEnvelope(sl, make([]byte, 32))
				assert.NoError(t, WriteExecutionPayloadEnvelopeChunk(stream, p2.Encoding(), wrapEnvelope(t, env)))
			}
		})

		req := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: startSlot, Count: count}
		envelopes, recvErr := SendExecutionPayloadEnvelopesByRangeRequest(ctx, clock, p1, p2.PeerID(), ctxMap, req)
		require.NoError(t, recvErr)
		require.Equal(t, int(count), len(envelopes))
		assert.Equal(t, startSlot, envelopeMessage(t, envelopes[0]).Slot())
		assert.Equal(t, startSlot+1, envelopeMessage(t, envelopes[1]).Slot())
		assert.Equal(t, startSlot+2, envelopeMessage(t, envelopes[2]).Slot())
	})

	t.Run("empty response from remote peer", func(t *testing.T) {
		p1 := p2ptest.NewTestP2P(t)
		p2 := p2ptest.NewTestP2P(t)
		p1.Connect(p2)

		p2.SetStreamHandler(topic, func(stream network.Stream) {
			defer func() {
				assert.NoError(t, stream.Close())
			}()
			// Read and discard request; send nothing.
			req := &pb.ExecutionPayloadEnvelopesByRangeRequest{}
			assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, req))
		})

		req := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: 5, Count: 10}
		envelopes, recvErr := SendExecutionPayloadEnvelopesByRangeRequest(ctx, clock, p1, p2.PeerID(), ctxMap, req)
		require.NoError(t, recvErr)
		assert.Equal(t, 0, len(envelopes))
	})

	t.Run("slot out of requested range returns error", func(t *testing.T) {
		p1 := p2ptest.NewTestP2P(t)
		p2 := p2ptest.NewTestP2P(t)
		p1.Connect(p2)

		startSlot := primitives.Slot(5)
		count := uint64(3)

		p2.SetStreamHandler(topic, func(stream network.Stream) {
			defer func() {
				assert.NoError(t, stream.Close())
			}()
			req := &pb.ExecutionPayloadEnvelopesByRangeRequest{}
			assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, req))
			// Send an envelope with a slot BEFORE the requested range.
			env := testSignedEnvelope(startSlot-1, make([]byte, 32))
			assert.NoError(t, WriteExecutionPayloadEnvelopeChunk(stream, p2.Encoding(), wrapEnvelope(t, env)))
		})

		req := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: startSlot, Count: count}
		_, recvErr := SendExecutionPayloadEnvelopesByRangeRequest(ctx, clock, p1, p2.PeerID(), ctxMap, req)
		require.NotNil(t, recvErr)
		assert.ErrorContains(t, "outside requested range", recvErr)
	})

	t.Run("slots not monotonically increasing returns error", func(t *testing.T) {
		p1 := p2ptest.NewTestP2P(t)
		p2 := p2ptest.NewTestP2P(t)
		p1.Connect(p2)

		startSlot := primitives.Slot(5)

		p2.SetStreamHandler(topic, func(stream network.Stream) {
			defer func() {
				assert.NoError(t, stream.Close())
			}()
			req := &pb.ExecutionPayloadEnvelopesByRangeRequest{}
			assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, req))
			// Send slot 6 first, then slot 5 (going backwards).
			env1 := testSignedEnvelope(startSlot+1, make([]byte, 32))
			env2 := testSignedEnvelope(startSlot, make([]byte, 32))
			assert.NoError(t, WriteExecutionPayloadEnvelopeChunk(stream, p2.Encoding(), wrapEnvelope(t, env1)))
			assert.NoError(t, WriteExecutionPayloadEnvelopeChunk(stream, p2.Encoding(), wrapEnvelope(t, env2)))
		})

		req := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: startSlot, Count: 10}
		_, recvErr := SendExecutionPayloadEnvelopesByRangeRequest(ctx, clock, p1, p2.PeerID(), ctxMap, req)
		require.NotNil(t, recvErr)
		assert.ErrorContains(t, "not greater than previous slot", recvErr)
	})

	t.Run("peer exceeds requested count returns error", func(t *testing.T) {
		p1 := p2ptest.NewTestP2P(t)
		p2 := p2ptest.NewTestP2P(t)
		p1.Connect(p2)

		startSlot := primitives.Slot(5)
		count := uint64(2)

		p2.SetStreamHandler(topic, func(stream network.Stream) {
			defer func() {
				assert.NoError(t, stream.Close())
			}()
			req := &pb.ExecutionPayloadEnvelopesByRangeRequest{}
			assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, req))
			// Send count+1 envelopes (one more than requested).
			for i := uint64(0); i <= count; i++ {
				env := testSignedEnvelope(startSlot+primitives.Slot(i), make([]byte, 32))
				assert.NoError(t, WriteExecutionPayloadEnvelopeChunk(stream, p2.Encoding(), wrapEnvelope(t, env)))
			}
		})

		req := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: startSlot, Count: count}
		_, recvErr := SendExecutionPayloadEnvelopesByRangeRequest(ctx, clock, p1, p2.PeerID(), ctxMap, req)
		require.NotNil(t, recvErr)
		assert.ErrorContains(t, "more execution payload envelopes than requested", recvErr)
	})
}

func TestSendExecutionPayloadEnvelopesByRangeRequest_AcrossHezeFork(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 1
	cfg.MaxRequestPayloads = 128
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()

	topic := fmt.Sprintf("%s/ssz_snappy", p2p.RPCExecutionPayloadEnvelopesByRangeTopicV1)
	forkSlot := primitives.Slot(cfg.SlotsPerEpoch)
	s := uint64(2*cfg.SlotsPerEpoch) * cfg.SecondsPerSlot
	clock := startup.NewClock(time.Now().Add(-time.Second*time.Duration(s)), params.BeaconConfig().GenesisValidatorsRoot)
	ctxMap, err := ContextByteVersionsForValRoot(clock.GenesisValidatorsRoot())
	require.NoError(t, err)

	hezeEnvelope := func(slot primitives.Slot) *pb.SignedExecutionPayloadEnvelopeHeze {
		gloas := testSignedEnvelope(slot, make([]byte, 32))
		return &pb.SignedExecutionPayloadEnvelopeHeze{
			Message: &pb.ExecutionPayloadEnvelopeHeze{
				Payload:               gloas.Message.Payload,
				ExecutionRequests:     gloas.Message.ExecutionRequests.Heze(),
				BuilderIndex:          gloas.Message.BuilderIndex,
				BeaconBlockRoot:       gloas.Message.BeaconBlockRoot,
				ParentBeaconBlockRoot: gloas.Message.ParentBeaconBlockRoot,
			},
			Signature: gloas.Signature,
		}
	}
	serve := func(t *testing.T, envelopes ...any) ([]interfaces.ROSignedExecutionPayloadEnvelope, error) {
		p1 := p2ptest.NewTestP2P(t)
		p2 := p2ptest.NewTestP2P(t)
		p1.Connect(p2)
		p2.SetStreamHandler(topic, func(stream network.Stream) {
			defer func() {
				assert.NoError(t, stream.Close())
			}()
			req := &pb.ExecutionPayloadEnvelopesByRangeRequest{}
			assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, req))
			for _, env := range envelopes {
				wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
				assert.NoError(t, err)
				assert.NoError(t, WriteExecutionPayloadEnvelopeChunk(stream, p2.Encoding(), wrapped))
			}
		})
		req := &pb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: forkSlot - 1, Count: 2}
		return SendExecutionPayloadEnvelopesByRangeRequest(t.Context(), clock, p1, p2.PeerID(), ctxMap, req)
	}

	got, err := serve(t, testSignedEnvelope(forkSlot-1, make([]byte, 32)), hezeEnvelope(forkSlot))
	require.NoError(t, err)
	require.Equal(t, 2, len(got))
	require.Equal(t, version.Gloas, envelopeMessage(t, got[0]).Version())
	require.Equal(t, version.Heze, envelopeMessage(t, got[1]).Version())

	// The context bytes follow the slot, so an envelope of the wrong fork for its slot does not decode.
	const undecodable = "failed to decode execution payload envelope"
	_, err = serve(t, hezeEnvelope(forkSlot-1))
	require.ErrorContains(t, undecodable, err)
	_, err = serve(t, testSignedEnvelope(forkSlot, make([]byte, 32)))
	require.ErrorContains(t, undecodable, err)
}
