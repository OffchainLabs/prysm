//go:build minimal

package validator

import (
	"bytes"
	"context"
	"math/big"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/kzg"
	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	opfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	mockExecution "github.com/OffchainLabs/prysm/v7/beacon-chain/execution/testing"
	mockp2p "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/pkg/errors"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func testGloasBlock(t *testing.T) (*consensusblocks.GetPayloadResponse, interfaces.SignedBeaconBlock) {
	t.Helper()

	payload := &enginev1.ExecutionPayloadGloas{
		ParentHash:    make([]byte, 32),
		FeeRecipient:  make([]byte, 20),
		StateRoot:     make([]byte, 32),
		ReceiptsRoot:  make([]byte, 32),
		LogsBloom:     make([]byte, 256),
		PrevRandao:    make([]byte, 32),
		BaseFeePerGas: make([]byte, 32),
		BlockHash:     make([]byte, 32),
		ExtraData:     make([]byte, 0),
	}
	ed, err := consensusblocks.WrappedExecutionPayloadGloas(payload)
	require.NoError(t, err)

	local := &consensusblocks.GetPayloadResponse{
		ExecutionData:          ed,
		Bid:                    big.NewInt(0),
		ExecutionRequestsGloas: &enginev1.ExecutionRequestsGloas{},
	}

	sBlk, err := consensusblocks.NewSignedBeaconBlock(util.NewBeaconBlockGloas())
	require.NoError(t, err)

	return local, sBlk
}

func TestStoreExecutionPayloadEnvelope(t *testing.T) {
	local, sBlk := testGloasBlock(t)

	vs := &Server{ExecutionPayloadEnvelopeCache: cache.NewExecutionPayloadEnvelopeCache()}
	envelope, err := vs.storeExecutionPayloadEnvelope(sBlk, local)
	require.NoError(t, err)
	require.Equal(t, sBlk.Block().Slot(), envelope.Slot())

	contents, ok := vs.ExecutionPayloadEnvelopeCache.Contents()
	require.Equal(t, true, ok)
	require.Equal(t, sBlk.Block().Slot(), contents.Envelope.Slot())
}

func TestExtractExecutionPayloadGloas(t *testing.T) {
	payload := &enginev1.ExecutionPayloadGloas{
		ParentHash:    make([]byte, 32),
		FeeRecipient:  make([]byte, 20),
		StateRoot:     make([]byte, 32),
		ReceiptsRoot:  make([]byte, 32),
		LogsBloom:     make([]byte, 256),
		PrevRandao:    make([]byte, 32),
		BaseFeePerGas: make([]byte, 32),
		BlockHash:     make([]byte, 32),
		ExtraData:     make([]byte, 0),
	}
	ed, err := consensusblocks.WrappedExecutionPayloadGloas(payload)
	require.NoError(t, err)

	local := &consensusblocks.GetPayloadResponse{
		ExecutionData: ed,
		Bid:           big.NewInt(0),
	}

	result := extractExecutionPayloadGloas(local)
	require.NotNil(t, result)
	require.DeepEqual(t, payload, result)
}

func TestExtractExecutionPayloadGloas_Nil(t *testing.T) {
	require.Equal(t, true, extractExecutionPayloadGloas(nil) == nil)
	require.Equal(t, true, extractExecutionPayloadGloas(&consensusblocks.GetPayloadResponse{}) == nil)
}

func TestGetExecutionPayloadEnvelopeRPC_NilRequest(t *testing.T) {
	vs := &Server{}
	_, err := vs.GetExecutionPayloadEnvelopeV2(t.Context(), nil)
	require.ErrorContains(t, "request cannot be nil", err)
}

func TestGetExecutionPayloadEnvelopeRPC_PreFork(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 10
	params.OverrideBeaconConfig(cfg)

	vs := &Server{}
	_, err := vs.GetExecutionPayloadEnvelopeV2(t.Context(), &ethpb.ExecutionPayloadEnvelopeRequest{
		Slot: 0, // epoch 0, before GloasForkEpoch 10
	})
	require.ErrorContains(t, "not supported before Gloas fork", err)
}

func TestPublishExecutionPayloadEnvelope_NilRequest(t *testing.T) {
	vs := &Server{}
	_, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), nil)
	require.ErrorContains(t, "must set contents or signed_envelope", err)

	_, err = vs.PublishExecutionPayloadEnvelopeV2(t.Context(), &ethpb.GenericSignedExecutionPayloadEnvelope{
		Envelope: &ethpb.GenericSignedExecutionPayloadEnvelope_Contents{
			Contents: &ethpb.SignedExecutionPayloadEnvelopeContents{SignedExecutionPayloadEnvelope: &ethpb.SignedExecutionPayloadEnvelope{}},
		},
	})
	require.ErrorContains(t, "signed envelope or payload cannot be nil", err)
}

func TestPublishExecutionPayloadEnvelope_PreFork(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 10
	params.OverrideBeaconConfig(cfg)

	vs := &Server{}
	_, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), &ethpb.GenericSignedExecutionPayloadEnvelope{
		Envelope: &ethpb.GenericSignedExecutionPayloadEnvelope_Contents{
			Contents: &ethpb.SignedExecutionPayloadEnvelopeContents{
				SignedExecutionPayloadEnvelope: &ethpb.SignedExecutionPayloadEnvelope{
					Message:   testEnvelope(0), // epoch 0, before GloasForkEpoch 10
					Signature: make([]byte, 96),
				},
			},
		},
	})
	require.ErrorContains(t, "not supported before Gloas fork", err)
}

func TestPublishExecutionPayloadEnvelope_StatelessContents_RejectsBadProofs(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	require.NoError(t, kzg.Start())

	blobCount := 2
	rawBlobs := make([]kzg.Blob, blobCount)
	for i := range rawBlobs {
		rawBlobs[i] = kzg.Blob{uint8(i + 1)}
	}
	_, proofsPerBlob := util.GenerateCellsAndProofs(t, rawBlobs)

	flatBlobs := make([][]byte, blobCount)
	for i, b := range rawBlobs {
		flatBlobs[i] = b[:]
	}
	flatProofs := make([][]byte, 0, blobCount*fieldparams.NumberOfColumns)
	for _, proofs := range proofsPerBlob {
		for _, p := range proofs {
			flatProofs = append(flatProofs, p[:])
		}
	}
	// Corrupt the first proof — verifyCellProofs must reject before any P2P/cache/receiver is touched.
	flatProofs[0] = bytes.Repeat([]byte{0xff}, 48)

	signed := &ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload:               &enginev1.ExecutionPayloadGloas{SlotNumber: 1, BlockHash: make([]byte, 32), ParentHash: make([]byte, 32)},
			ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
			BeaconBlockRoot:       make([]byte, 32),
			ParentBeaconBlockRoot: make([]byte, 32),
		},
		Signature: make([]byte, 96),
	}

	vs := &Server{}
	_, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), &ethpb.GenericSignedExecutionPayloadEnvelope{
		Envelope: &ethpb.GenericSignedExecutionPayloadEnvelope_Contents{
			Contents: &ethpb.SignedExecutionPayloadEnvelopeContents{
				SignedExecutionPayloadEnvelope: signed,
				Blobs:                          flatBlobs,
				KzgProofs:                      flatProofs,
			},
		},
	})
	require.ErrorContains(t, "kzg verification failed", err)
}

// Stateless (builder) publish must build partial columns from the supplied blobs when partial
// columns are supported, mirroring the self-build arm — otherwise builder envelopes broadcast full
// columns but zero partials.
func TestSidecarsFromContents_BuildsPartialColumns(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	require.NoError(t, kzg.Start())

	blobCount := 2
	rawBlobs := make([]kzg.Blob, blobCount)
	for i := range rawBlobs {
		rawBlobs[i] = kzg.Blob{uint8(i + 1)}
	}
	_, proofsPerBlob := util.GenerateCellsAndProofs(t, rawBlobs)

	flatBlobs := make([][]byte, blobCount)
	for i, b := range rawBlobs {
		flatBlobs[i] = b[:]
	}
	flatProofs := make([][]byte, 0, blobCount*fieldparams.NumberOfColumns)
	for _, proofs := range proofsPerBlob {
		for _, p := range proofs {
			flatProofs = append(flatProofs, p[:])
		}
	}

	var blockRoot [32]byte

	// Partial columns enabled: one fully-included partial per full sidecar, with a Gloas group id.
	vs := &Server{ExecutionEngineCaller: &mockExecution.EngineClient{PartialColumnsSupportedFlag: true}}
	sidecars, partials, err := vs.sidecarsFromContents(flatBlobs, flatProofs, 1, blockRoot)
	require.NoError(t, err)
	require.Equal(t, fieldparams.NumberOfColumns, len(sidecars))
	require.Equal(t, len(sidecars), len(partials))
	for i := range partials {
		require.Equal(t, true, partials[i].IsComplete())
		// Gloas partial-column group ids are versioned with a 0x01 prefix byte.
		require.Equal(t, byte(0x01), partials[i].GroupID()[0])
	}

	// Partial columns disabled: full sidecars only, no partials.
	vsOff := &Server{ExecutionEngineCaller: &mockExecution.EngineClient{PartialColumnsSupportedFlag: false}}
	sidecarsOff, partialsOff, err := vsOff.sidecarsFromContents(flatBlobs, flatProofs, 1, blockRoot)
	require.NoError(t, err)
	require.Equal(t, fieldparams.NumberOfColumns, len(sidecarsOff))
	require.Equal(t, 0, len(partialsOff))
}

func TestGetExecutionPayloadEnvelopeRPC_Success(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	envelope := &ethpb.ExecutionPayloadEnvelope{
		Payload: &enginev1.ExecutionPayloadGloas{
			ParentHash:    make([]byte, 32),
			FeeRecipient:  make([]byte, 20),
			StateRoot:     make([]byte, 32),
			ReceiptsRoot:  make([]byte, 32),
			LogsBloom:     make([]byte, 256),
			PrevRandao:    make([]byte, 32),
			BaseFeePerGas: make([]byte, 32),
			BlockHash:     make([]byte, 32),
			SlotNumber:    1,
		},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
		BuilderIndex:          primitives.BuilderIndex(0),
		BeaconBlockRoot:       make([]byte, 32),
		ParentBeaconBlockRoot: make([]byte, 32),
	}

	vs := &Server{ExecutionPayloadEnvelopeCache: cache.NewExecutionPayloadEnvelopeCache()}
	vs.ExecutionPayloadEnvelopeCache.Set(&cache.ExecutionPayloadContents{Envelope: wrapTestEnvelope(t, envelope)})

	resp, err := vs.GetExecutionPayloadEnvelopeV2(t.Context(), &ethpb.ExecutionPayloadEnvelopeRequest{
		Slot: 1,
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NotNil(t, resp.Envelope)
	wantHTR, err := envelope.HashTreeRoot()
	require.NoError(t, err)
	gotHTR, err := resp.Envelope.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, wantHTR, gotHTR)
}

// Stateful publish: bare signed_envelope arm must match the cached envelope by HTR.
func TestPublishExecutionPayloadEnvelope_SignedEnvelopeArm(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	envelope := testEnvelope(1)
	signed := &ethpb.SignedExecutionPayloadEnvelope{Message: envelope, Signature: make([]byte, 96)}
	statefulReq := &ethpb.GenericSignedExecutionPayloadEnvelope{
		Envelope: &ethpb.GenericSignedExecutionPayloadEnvelope_SignedEnvelope{SignedEnvelope: signed},
	}

	t.Run("cache miss", func(t *testing.T) {
		vs := &Server{ExecutionPayloadEnvelopeCache: cache.NewExecutionPayloadEnvelopeCache()}
		_, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), statefulReq)
		require.ErrorContains(t, "no cached blobs and KZG proofs", err)
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
	})

	t.Run("cached envelope mismatch", func(t *testing.T) {
		tampered := proto.Clone(envelope).(*ethpb.ExecutionPayloadEnvelope)
		tampered.BuilderIndex = envelope.BuilderIndex + 1
		vs := &Server{ExecutionPayloadEnvelopeCache: cache.NewExecutionPayloadEnvelopeCache()}
		vs.ExecutionPayloadEnvelopeCache.Set(&cache.ExecutionPayloadContents{Envelope: wrapTestEnvelope(t, tampered)})
		_, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), statefulReq)
		require.ErrorContains(t, "does not match submitted envelope", err)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("success", func(t *testing.T) {
		broadcaster := &mockp2p.MockBroadcaster{}
		receiver := &mockExecutionPayloadEnvelopeReceiver{done: make(chan struct{})}
		vs := &Server{
			Ctx:                              t.Context(),
			P2P:                              broadcaster,
			ExecutionPayloadEnvelopeReceiver: receiver,
			ExecutionPayloadEnvelopeCache:    cache.NewExecutionPayloadEnvelopeCache(),
			OperationNotifier:                &mockChain.MockOperationNotifier{},
		}
		vs.ExecutionPayloadEnvelopeCache.Set(&cache.ExecutionPayloadContents{Envelope: wrapTestEnvelope(t, envelope)})
		resp, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), statefulReq)
		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Equal(t, true, broadcaster.BroadcastCalled.Load())
		waitForEnvelopeImport(t, receiver)
		require.Equal(t, int32(1), receiver.calls.Load())
	})
}

func TestPublishExecutionPayloadEnvelope_Success(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	broadcaster := &mockp2p.MockBroadcaster{}
	receiver := &mockExecutionPayloadEnvelopeReceiver{done: make(chan struct{})}
	notifier := &mockChain.MockOperationNotifier{}
	events := make(chan *feed.Event, 1)
	sub := notifier.OperationFeed().Subscribe(events)
	defer sub.Unsubscribe()
	vs := &Server{
		Ctx:                              t.Context(),
		P2P:                              broadcaster,
		ExecutionPayloadEnvelopeReceiver: receiver,
		OperationNotifier:                notifier,
	}

	blockHash := bytesutil.PadTo([]byte{0xaa}, 32)
	blockRoot := bytesutil.PadTo([]byte{0xbb}, 32)
	req := &ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload: &enginev1.ExecutionPayloadGloas{
				ParentHash:    make([]byte, 32),
				FeeRecipient:  make([]byte, 20),
				StateRoot:     make([]byte, 32),
				ReceiptsRoot:  make([]byte, 32),
				LogsBloom:     make([]byte, 256),
				PrevRandao:    make([]byte, 32),
				BaseFeePerGas: make([]byte, 32),
				BlockHash:     blockHash,
				ExtraData:     make([]byte, 0),
				SlotNumber:    1,
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
			BuilderIndex:          7,
			BeaconBlockRoot:       blockRoot,
			ParentBeaconBlockRoot: make([]byte, 32),
		},
		Signature: make([]byte, 96),
	}

	resp, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), &ethpb.GenericSignedExecutionPayloadEnvelope{
		Envelope: &ethpb.GenericSignedExecutionPayloadEnvelope_Contents{
			Contents: &ethpb.SignedExecutionPayloadEnvelopeContents{SignedExecutionPayloadEnvelope: req},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, true, broadcaster.BroadcastCalled.Load())
	require.Equal(t, 1, len(broadcaster.BroadcastMessages))
	require.DeepEqual(t, []primitives.Epoch{0}, broadcaster.BroadcastEpochs)
	waitForEnvelopeImport(t, receiver)
	require.Equal(t, int32(1), receiver.calls.Load())

	// An envelope published through the API fires execution_payload_gossip like one from gossip.
	require.Equal(t, 1, len(events))
	ev := <-events
	require.Equal(t, feed.EventType(opfeed.ExecutionPayloadGossipReceived), ev.Type)
	require.DeepEqual(t, &opfeed.ExecutionPayloadGossipReceivedData{
		Slot:         1,
		BuilderIndex: 7,
		BlockHash:    bytesutil.ToBytes32(blockHash),
		BlockRoot:    bytesutil.ToBytes32(blockRoot),
	}, ev.Data)
}

func TestPublishExecutionPayloadEnvelope_ImportFailureDoesNotFailPublish(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	broadcaster := &mockp2p.MockBroadcaster{}
	receiver := &mockExecutionPayloadEnvelopeReceiver{err: errors.New("import failed"), done: make(chan struct{})}
	vs := &Server{
		Ctx:                              t.Context(),
		P2P:                              broadcaster,
		ExecutionPayloadEnvelopeReceiver: receiver,
		OperationNotifier:                &mockChain.MockOperationNotifier{},
	}

	req := &ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload: &enginev1.ExecutionPayloadGloas{
				ParentHash:    make([]byte, 32),
				FeeRecipient:  make([]byte, 20),
				StateRoot:     make([]byte, 32),
				ReceiptsRoot:  make([]byte, 32),
				LogsBloom:     make([]byte, 256),
				PrevRandao:    make([]byte, 32),
				BaseFeePerGas: make([]byte, 32),
				BlockHash:     make([]byte, 32),
				ExtraData:     make([]byte, 0),
				SlotNumber:    1,
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
			BeaconBlockRoot:       make([]byte, 32),
			ParentBeaconBlockRoot: make([]byte, 32),
		},
		Signature: make([]byte, 96),
	}

	resp, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), &ethpb.GenericSignedExecutionPayloadEnvelope{
		Envelope: &ethpb.GenericSignedExecutionPayloadEnvelope_Contents{
			Contents: &ethpb.SignedExecutionPayloadEnvelopeContents{SignedExecutionPayloadEnvelope: req},
		},
	})
	// Background import failure must not fail the publish.
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, true, broadcaster.BroadcastCalled.Load())
	waitForEnvelopeImport(t, receiver)
}

// Contents-arm sidecar selection: precomputed columns are reused only for the cached envelope,
// and a cache hit skips verification of the submitted blob data.
func TestPublishExecutionPayloadEnvelope_ContentsArmCachedColumns(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	envelope := testEnvelope(1)
	signed := &ethpb.SignedExecutionPayloadEnvelope{Message: envelope, Signature: make([]byte, 96)}

	// Zero-valued cells and proofs suffice: no subtest path performs KZG operations on them.
	columns, err := peerdas.DataColumnSidecarsGloas(
		[][]kzg.Cell{make([]kzg.Cell, fieldparams.NumberOfColumns)},
		[][]kzg.Proof{make([]kzg.Proof, fieldparams.NumberOfColumns)},
		1, bytesutil.ToBytes32(envelope.BeaconBlockRoot),
	)
	require.NoError(t, err)

	newServer := func(t *testing.T, cached *ethpb.ExecutionPayloadEnvelope) (*Server, *mockExecutionPayloadEnvelopeReceiver, *mockChain.ChainService) {
		envReceiver := &mockExecutionPayloadEnvelopeReceiver{done: make(chan struct{})}
		chain := &mockChain.ChainService{}
		vs := &Server{
			Ctx:                              t.Context(),
			P2P:                              &mockp2p.MockBroadcaster{},
			ExecutionPayloadEnvelopeReceiver: envReceiver,
			DataColumnReceiver:               chain,
			ExecutionPayloadEnvelopeCache:    cache.NewExecutionPayloadEnvelopeCache(),
			OperationNotifier:                &mockChain.MockOperationNotifier{},
		}
		vs.ExecutionPayloadEnvelopeCache.Set(&cache.ExecutionPayloadContents{Envelope: wrapTestEnvelope(t, cached), DataColumns: columns})
		return vs, envReceiver, chain
	}

	contentsReq := func(blobs, kzgProofs [][]byte) *ethpb.GenericSignedExecutionPayloadEnvelope {
		return &ethpb.GenericSignedExecutionPayloadEnvelope{
			Envelope: &ethpb.GenericSignedExecutionPayloadEnvelope_Contents{
				Contents: &ethpb.SignedExecutionPayloadEnvelopeContents{
					SignedExecutionPayloadEnvelope: signed,
					Blobs:                          blobs,
					KzgProofs:                      kzgProofs,
				},
			},
		}
	}

	t.Run("same-slot cached candidate with a different root is not used", func(t *testing.T) {
		other := proto.Clone(envelope).(*ethpb.ExecutionPayloadEnvelope)
		other.BuilderIndex = envelope.BuilderIndex + 1
		vs, envReceiver, chain := newServer(t, other)

		_, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), contentsReq(nil, nil))
		require.NoError(t, err)
		// Sidecars are received before the envelope import, so the count is final here.
		waitForEnvelopeImport(t, envReceiver)
		require.Equal(t, 0, len(chain.DataColumns))
	})

	t.Run("matching cached envelope reuses cached columns without verifying blob data", func(t *testing.T) {
		vs, envReceiver, chain := newServer(t, envelope)

		// Unverifiable proofs pass only because the cached columns are reused and never rebuilt.
		blob := kzg.Blob{1}
		badProofs := make([][]byte, fieldparams.NumberOfColumns)
		for i := range badProofs {
			badProofs[i] = bytes.Repeat([]byte{0xff}, 48)
		}
		_, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), contentsReq([][]byte{blob[:]}, badProofs))
		require.NoError(t, err)
		waitForEnvelopeImport(t, envReceiver)
		require.Equal(t, fieldparams.NumberOfColumns, len(chain.DataColumns))
	})
}

// testEnvelope returns a minimally populated execution payload envelope for the slot.
func testEnvelope(slot primitives.Slot) *ethpb.ExecutionPayloadEnvelope {
	return &ethpb.ExecutionPayloadEnvelope{
		Payload: &enginev1.ExecutionPayloadGloas{
			ParentHash:    make([]byte, 32),
			FeeRecipient:  make([]byte, 20),
			StateRoot:     make([]byte, 32),
			ReceiptsRoot:  make([]byte, 32),
			LogsBloom:     make([]byte, 256),
			PrevRandao:    make([]byte, 32),
			BaseFeePerGas: make([]byte, 32),
			BlockHash:     make([]byte, 32),
			ExtraData:     make([]byte, 0),
			SlotNumber:    slot,
		},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
		BuilderIndex:          0,
		BeaconBlockRoot:       make([]byte, 32),
		ParentBeaconBlockRoot: make([]byte, 32),
	}
}

type mockExecutionPayloadEnvelopeReceiver struct {
	calls atomic.Int32
	err   error
	done  chan struct{}
}

func (m *mockExecutionPayloadEnvelopeReceiver) ReceiveExecutionPayloadEnvelope(_ context.Context, _ interfaces.ROSignedExecutionPayloadEnvelope) error {
	m.calls.Add(1)
	if m.done != nil {
		close(m.done)
	}
	return m.err
}

func waitForEnvelopeImport(t *testing.T, m *mockExecutionPayloadEnvelopeReceiver) {
	t.Helper()
	select {
	case <-m.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for background envelope import")
	}
}

func TestExecutionPayloadEnvelope_Heze(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 1
	params.OverrideBeaconConfig(cfg)
	hezeSlot := params.BeaconConfig().SlotsPerEpoch

	requests := &enginev1.ExecutionRequestsHeze{
		BuilderPqRegistrations: []*enginev1.BuilderPQRegistrationRequest{{
			SourceAddress: bytes.Repeat([]byte{1}, 20),
			BuilderPubkey: bytes.Repeat([]byte{2}, 48),
			PqData:        bytes.Repeat([]byte{3}, 40),
		}},
	}
	hezeEnvelope := func(slot primitives.Slot) *ethpb.ExecutionPayloadEnvelopeHeze {
		gloas := testEnvelope(slot)
		return &ethpb.ExecutionPayloadEnvelopeHeze{
			Payload:               gloas.Payload,
			ExecutionRequests:     requests,
			BeaconBlockRoot:       gloas.BeaconBlockRoot,
			ParentBeaconBlockRoot: gloas.ParentBeaconBlockRoot,
		}
	}
	publish := func(vs *Server, envelope any) error {
		req := &ethpb.GenericSignedExecutionPayloadEnvelope{}
		switch e := envelope.(type) {
		case *ethpb.ExecutionPayloadEnvelope:
			req.Envelope = &ethpb.GenericSignedExecutionPayloadEnvelope_SignedEnvelope{
				SignedEnvelope: &ethpb.SignedExecutionPayloadEnvelope{Message: e, Signature: make([]byte, 96)},
			}
		case *ethpb.ExecutionPayloadEnvelopeHeze:
			req.Envelope = &ethpb.GenericSignedExecutionPayloadEnvelope_SignedEnvelopeHeze{
				SignedEnvelopeHeze: &ethpb.SignedExecutionPayloadEnvelopeHeze{Message: e, Signature: make([]byte, 96)},
			}
		}
		_, err := vs.PublishExecutionPayloadEnvelopeV2(t.Context(), req)
		return err
	}

	t.Run("stored, served and published as heze", func(t *testing.T) {
		ed, err := consensusblocks.WrappedExecutionPayloadGloas(testEnvelope(hezeSlot).Payload)
		require.NoError(t, err)
		local := &consensusblocks.GetPayloadResponse{ExecutionData: ed, Bid: big.NewInt(0), ExecutionRequestsHeze: requests}
		blk := util.NewBeaconBlockHeze()
		blk.Block.Slot = hezeSlot
		sBlk, err := consensusblocks.NewSignedBeaconBlock(blk)
		require.NoError(t, err)

		broadcaster := &mockp2p.MockBroadcaster{}
		receiver := &mockExecutionPayloadEnvelopeReceiver{done: make(chan struct{})}
		vs := &Server{
			Ctx:                              t.Context(),
			P2P:                              broadcaster,
			ExecutionPayloadEnvelopeReceiver: receiver,
			ExecutionPayloadEnvelopeCache:    cache.NewExecutionPayloadEnvelopeCache(),
			OperationNotifier:                &mockChain.MockOperationNotifier{},
		}
		stored, err := vs.storeExecutionPayloadEnvelope(sBlk, local)
		require.NoError(t, err)
		require.Equal(t, version.Heze, stored.Version())

		resp, err := vs.GetExecutionPayloadEnvelopeV2(t.Context(), &ethpb.ExecutionPayloadEnvelopeRequest{Slot: hezeSlot})
		require.NoError(t, err)
		require.Equal(t, true, resp.Envelope == nil)
		require.NotNil(t, resp.EnvelopeHeze)
		require.DeepEqual(t, requests, resp.EnvelopeHeze.ExecutionRequests)

		require.NoError(t, publish(vs, resp.EnvelopeHeze))
		require.Equal(t, 1, len(broadcaster.BroadcastMessages))
		_, ok := broadcaster.BroadcastMessages[0].(*ethpb.SignedExecutionPayloadEnvelopeHeze)
		require.Equal(t, true, ok)
		require.DeepEqual(t, []primitives.Epoch{1}, broadcaster.BroadcastEpochs)
		waitForEnvelopeImport(t, receiver)
	})

	for name, envelope := range map[string]any{
		"gloas envelope at a heze slot": testEnvelope(hezeSlot),
		"heze envelope at a gloas slot": hezeEnvelope(1),
	} {
		t.Run(name, func(t *testing.T) {
			vs := &Server{ExecutionPayloadEnvelopeCache: cache.NewExecutionPayloadEnvelopeCache()}
			vs.ExecutionPayloadEnvelopeCache.Set(&cache.ExecutionPayloadContents{Envelope: wrapTestEnvelope(t, envelope)})
			err := publish(vs, envelope)
			require.ErrorContains(t, "execution payload envelope at slot", err)
			require.Equal(t, codes.InvalidArgument, status.Code(err))
		})
	}
}

func TestExecutionPayloadEnvelopeV1_RejectsOlderValidatorClients(t *testing.T) {
	vs := &Server{}
	_, err := vs.GetExecutionPayloadEnvelope(t.Context(), &ethpb.ExecutionPayloadEnvelopeRequest{Slot: 1})
	require.ErrorContains(t, "validator client is too old", err)
	_, err = vs.PublishExecutionPayloadEnvelope(t.Context(), &ethpb.GenericSignedExecutionPayloadEnvelope{})
	require.ErrorContains(t, "validator client is too old", err)
}

func wrapTestEnvelope(t *testing.T, envelope any) interfaces.ROExecutionPayloadEnvelope {
	t.Helper()
	wrapped, err := consensusblocks.WrappedROExecutionPayloadEnvelope(envelope)
	require.NoError(t, err)
	return wrapped
}

func TestSetBlockParentExecutionRequests(t *testing.T) {
	gloasRequests := &enginev1.ExecutionRequestsGloas{
		BuilderExits: []*enginev1.BuilderExitRequest{{SourceAddress: make([]byte, 20), Pubkey: make([]byte, 48)}},
	}
	hezeRequests := gloasRequests.Heze()
	hezeRequests.BuilderPqRegistrations = []*enginev1.BuilderPQRegistrationRequest{{
		SourceAddress: make([]byte, 20), BuilderPubkey: make([]byte, 48), PqData: make([]byte, 40),
	}}

	gloasBlk, err := consensusblocks.NewSignedBeaconBlock(util.NewBeaconBlockGloas())
	require.NoError(t, err)
	require.NoError(t, setBlockParentExecutionRequests(gloasBlk, gloasRequests))
	got, err := gloasBlk.Block().Body().ParentExecutionRequests()
	require.NoError(t, err)
	require.Equal(t, 1, len(got.BuilderExits))
	require.ErrorContains(t, "not supported", setBlockParentExecutionRequests(gloasBlk, hezeRequests))

	hezeBlk, err := consensusblocks.NewSignedBeaconBlock(util.NewBeaconBlockHeze())
	require.NoError(t, err)
	require.NoError(t, setBlockParentExecutionRequests(hezeBlk, gloasRequests))
	gotHeze, err := hezeBlk.Block().Body().ParentExecutionRequestsHeze()
	require.NoError(t, err)
	require.Equal(t, 1, len(gotHeze.BuilderExits))
	require.Equal(t, 0, len(gotHeze.BuilderPqRegistrations))
	require.NoError(t, setBlockParentExecutionRequests(hezeBlk, hezeRequests))
	gotHeze, err = hezeBlk.Block().Body().ParentExecutionRequestsHeze()
	require.NoError(t, err)
	require.Equal(t, 1, len(gotHeze.BuilderPqRegistrations))

	require.ErrorContains(t, "unsupported execution requests type", setBlockParentExecutionRequests(hezeBlk, nil))
}
