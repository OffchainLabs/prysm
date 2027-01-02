package sync

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	chainMock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	testDB "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	mockExecution "github.com/OffchainLabs/prysm/v7/beacon-chain/execution/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	p2ptypes "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	libp2pcore "github.com/libp2p/go-libp2p/core"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/protocol"
)

func TestRPCHandlerByTopicFromFork_IzarMetadata(t *testing.T) {
	s := &Service{}
	heze, err := s.rpcHandlerByTopicFromFork(version.Heze)
	require.NoError(t, err)
	izar, err := s.rpcHandlerByTopicFromFork(version.Izar)
	require.NoError(t, err)

	require.Equal(t, len(heze), len(izar))
	for topic, handler := range heze {
		if topic == p2p.RPCMetaDataTopicV3 {
			topic = p2p.RPCMetaDataTopicV4
		}
		got, ok := izar[topic]
		require.Equal(t, true, ok, "topic %s", topic)
		require.Equal(t, reflect.ValueOf(handler).Pointer(), reflect.ValueOf(got).Pointer(), "wrong handler for %s", topic)
	}
	_, ok := izar[p2p.RPCMetaDataTopicV3]
	require.Equal(t, false, ok)
	_, ok = heze[p2p.RPCMetaDataTopicV4]
	require.Equal(t, false, ok)
}

func TestRegisterRPC_MetadataV4HasNoRequestBody(t *testing.T) {
	local, remote := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
	t.Cleanup(func() {
		require.NoError(t, remote.BHost.Close())
		require.NoError(t, local.BHost.Close())
	})
	remote.Connect(local)
	s := &Service{ctx: t.Context(), cfg: &config{p2p: local}, rateLimiter: newRateLimiter(local)}

	received := make(chan struct{}, 1)
	s.registerRPC(p2p.RPCMetaDataTopicV4, func(context.Context, any, libp2pcore.Stream) error {
		received <- struct{}{}
		return nil
	})
	stream, err := remote.BHost.NewStream(t.Context(), local.BHost.ID(), protocol.ID(p2p.RPCMetaDataTopicV4+local.Encoding().ProtocolSuffix()))
	require.NoError(t, err)
	defer stream.Close() // nolint:errcheck
	require.NoError(t, stream.CloseWrite())

	select {
	case <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("The metadata handler was not called for a request without a body")
	}
}

func izarSignedEnvelope(slot primitives.Slot, root [32]byte) *ethpb.SignedExecutionPayloadEnvelopeIzar {
	gloas := testSignedEnvelope(slot, root[:])
	return &ethpb.SignedExecutionPayloadEnvelopeIzar{
		Message: &ethpb.ExecutionPayloadEnvelopeIzar{
			Payload:               gloas.Message.Payload,
			ExecutionRequests:     &enginev1.ExecutionRequestsIzar{},
			BuilderIndex:          gloas.Message.BuilderIndex,
			BeaconBlockRoot:       gloas.Message.BeaconBlockRoot,
			ParentBeaconBlockRoot: gloas.Message.ParentBeaconBlockRoot,
		},
		Signature: bytes.Repeat([]byte{0x07}, fieldparams.XMSSSignatureLength),
	}
}

func izarEnvelopeRPCConfig(t *testing.T) *params.BeaconChainConfig {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 1
	cfg.IzarForkEpoch = 2
	cfg.MaxRequestPayloads = 128
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()
	return params.BeaconConfig()
}

func TestSendExecutionPayloadEnvelopesByRangeRequest_AcrossIzarFork(t *testing.T) {
	cfg := izarEnvelopeRPCConfig(t)
	topic := fmt.Sprintf("%s/ssz_snappy", p2p.RPCExecutionPayloadEnvelopesByRangeTopicV1)
	forkSlot := primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch
	clock := startup.NewClock(time.Now(), cfg.GenesisValidatorsRoot, startup.WithSlotAsNow(forkSlot+cfg.SlotsPerEpoch))
	ctxMap, err := ContextByteVersionsForValRoot(clock.GenesisValidatorsRoot())
	require.NoError(t, err)

	hezeEnvelope := func(slot primitives.Slot) *ethpb.SignedExecutionPayloadEnvelopeHeze {
		gloas := testSignedEnvelope(slot, make([]byte, 32))
		return &ethpb.SignedExecutionPayloadEnvelopeHeze{
			Message: &ethpb.ExecutionPayloadEnvelopeHeze{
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
		p1, p2 := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
		p1.Connect(p2)
		p2.SetStreamHandler(topic, func(stream network.Stream) {
			defer func() {
				assert.NoError(t, stream.Close())
			}()
			req := &ethpb.ExecutionPayloadEnvelopesByRangeRequest{}
			assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, req))
			for _, env := range envelopes {
				wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
				assert.NoError(t, err)
				assert.NoError(t, WriteExecutionPayloadEnvelopeChunk(stream, p2.Encoding(), wrapped))
			}
		})
		req := &ethpb.ExecutionPayloadEnvelopesByRangeRequest{StartSlot: forkSlot - 1, Count: 2}
		return SendExecutionPayloadEnvelopesByRangeRequest(t.Context(), clock, p1, p2.PeerID(), ctxMap, req)
	}

	izarEnvelope := izarSignedEnvelope(forkSlot, [32]byte{})
	got, err := serve(t, hezeEnvelope(forkSlot-1), izarEnvelope)
	require.NoError(t, err)
	require.Equal(t, 2, len(got))
	require.Equal(t, version.Heze, envelopeMessage(t, got[0]).Version())
	require.Equal(t, version.Izar, envelopeMessage(t, got[1]).Version())
	require.DeepEqual(t, izarEnvelope.Signature, got[1].XMSSSignature())

	// The context bytes follow the slot, so an envelope of the wrong fork for its slot does not decode.
	const undecodable = "failed to decode execution payload envelope"
	_, err = serve(t, izarSignedEnvelope(forkSlot-1, [32]byte{}))
	require.ErrorContains(t, undecodable, err)
	_, err = serve(t, hezeEnvelope(forkSlot))
	require.ErrorContains(t, undecodable, err)
}

func TestExecutionPayloadEnvelopesByRootRPCHandler_IzarEnvelope(t *testing.T) {
	cfg := izarEnvelopeRPCConfig(t)
	ctx := t.Context()
	topic := fmt.Sprintf("%s/ssz_snappy", p2p.RPCExecutionPayloadEnvelopesByRootTopicV1)
	forkSlot := primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch
	ctxMap, err := ContextByteVersionsForValRoot(cfg.GenesisValidatorsRoot)
	require.NoError(t, err)

	root := [32]byte{9}
	envelope := izarSignedEnvelope(forkSlot+1, root)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(envelope)
	require.NoError(t, err)
	beaconDB := testDB.SetupDB(t)
	require.NoError(t, beaconDB.SaveExecutionPayloadEnvelope(ctx, wrapped))
	payload := envelope.Message.Payload
	reconstructor := &mockExecution.EngineClient{
		SlotByBlockHash: map[[32]byte]primitives.Slot{root: payload.SlotNumber},
		ExecutionPayloadByBlockHash: map[[32]byte]*enginev1.ExecutionPayload{root: {
			ParentHash: payload.ParentHash, FeeRecipient: payload.FeeRecipient, StateRoot: payload.StateRoot,
			ReceiptsRoot: payload.ReceiptsRoot, LogsBloom: payload.LogsBloom, PrevRandao: payload.PrevRandao,
			BaseFeePerGas: payload.BaseFeePerGas, BlockHash: payload.BlockHash,
		}},
	}

	local, remote := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
	t.Cleanup(func() { assert.NoError(t, local.BHost.Close()) })
	t.Cleanup(func() { assert.NoError(t, remote.BHost.Close()) })
	local.Connect(remote)
	clock := startup.NewClock(time.Now(), cfg.GenesisValidatorsRoot, startup.WithSlotAsNow(forkSlot+2))
	svc := &Service{
		cfg: &config{
			p2p: remote, beaconDB: beaconDB, clock: clock, executionReconstructor: reconstructor,
			chain: &chainMock.ChainService{FinalizedCheckPoint: &ethpb.Checkpoint{Epoch: 1}},
		},
		rateLimiter: newRateLimiter(remote),
	}
	t.Cleanup(svc.rateLimiter.free)
	handlerDone := make(chan error, 1)
	remote.SetStreamHandler(topic, func(stream network.Stream) {
		defer func() { _ = stream.Close() }()
		req := new(p2ptypes.ExecutionPayloadEnvelopesByRootReq)
		if err := remote.Encoding().DecodeWithMaxLength(stream, req); err != nil {
			handlerDone <- err
			return
		}
		handlerDone <- svc.executionPayloadEnvelopesByRootRPCHandler(ctx, req, stream)
	})

	roots := p2ptypes.ExecutionPayloadEnvelopesByRootReq{root}
	received, err := SendExecutionPayloadEnvelopesByRootRequest(ctx, clock, local, remote.PeerID(), ctxMap, &roots)
	require.NoError(t, err)
	select {
	case err := <-handlerDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for payload envelope handler")
	}
	require.Equal(t, 1, len(received))
	got, ok := received[0].Proto().(*ethpb.SignedExecutionPayloadEnvelopeIzar)
	require.Equal(t, true, ok)
	require.DeepEqual(t, envelope.Signature, got.Signature)
	require.Equal(t, root, bytesutil.ToBytes32(got.Message.BeaconBlockRoot))
	require.Equal(t, forkSlot+1, got.Message.Payload.SlotNumber)
}
