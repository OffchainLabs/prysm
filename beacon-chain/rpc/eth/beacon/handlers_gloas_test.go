package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	ssz "github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/kzg"
	chainMock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	dbTest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	executiontesting "github.com/OffchainLabs/prysm/v7/beacon-chain/execution/testing"
	mockp2p "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/lookup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/testutil"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	mock2 "github.com/OffchainLabs/prysm/v7/testing/mock"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

type mockEnvelopeVerifier struct {
	errSlotAboveFinalized error
	errSlotMatchesBlock   error
	errBuilderValid       error
	errPayloadHash        error
	errExecutionRequests  error
	errSignature          error
}

var _ verification.ExecutionPayloadEnvelopeVerifier = &mockEnvelopeVerifier{}

func (*mockEnvelopeVerifier) VerifyBlockRootSeen(_ func([32]byte) bool) error  { return nil }
func (*mockEnvelopeVerifier) VerifyBlockRootValid(_ func([32]byte) bool) error { return nil }
func (m *mockEnvelopeVerifier) VerifySlotAboveFinalized(_ primitives.Epoch) error {
	return m.errSlotAboveFinalized
}
func (m *mockEnvelopeVerifier) VerifySlotMatchesBlock(_ primitives.Slot) error {
	return m.errSlotMatchesBlock
}
func (*mockEnvelopeVerifier) VerifyPayloadMatchesBlock(_ interfaces.ReadOnlyBeaconBlock, _ interfaces.ROExecutionPayloadBid, _ time.Time) error {
	return nil
}
func (m *mockEnvelopeVerifier) VerifyBuilderValid(_ interfaces.ROExecutionPayloadBid) error {
	return m.errBuilderValid
}
func (m *mockEnvelopeVerifier) VerifyPayloadHash(_ interfaces.ROExecutionPayloadBid) error {
	return m.errPayloadHash
}
func (m *mockEnvelopeVerifier) VerifyExecutionRequestsRoot(_ interfaces.ROExecutionPayloadBid) error {
	return m.errExecutionRequests
}
func (*mockEnvelopeVerifier) VerifyExecutionRequestsLimits() error { return nil }
func (*mockEnvelopeVerifier) VerifyWithdrawalsLimit() error        { return nil }
func (*mockEnvelopeVerifier) VerifyTransactionsLimit(_ interfaces.ROExecutionPayloadBid, _ uint64, _ bool) error {
	return nil
}
func (*mockEnvelopeVerifier) VerifyNoEmptyTransactions() error { return nil }
func (*mockEnvelopeVerifier) VerifyExecutionBlockHash() error  { return nil }
func (m *mockEnvelopeVerifier) VerifySignature(_ context.Context, _ state.ReadOnlyBeaconState) error {
	return m.errSignature
}
func (m *mockEnvelopeVerifier) VerifySignatureWithPubkey(_ [fieldparams.BLSPubkeyLength]byte, _ [32]byte) error {
	return m.errSignature
}
func (*mockEnvelopeVerifier) SatisfyRequirement(_ verification.Requirement) {}

func gloasBlockWithBid(t *testing.T, slot primitives.Slot, bid *ethpb.SignedExecutionPayloadBid) interfaces.ReadOnlySignedBeaconBlock {
	t.Helper()
	sb := util.NewBeaconBlockGloas()
	sb.Block.Slot = slot
	sb.Block.Body.SignedExecutionPayloadBid = bid
	signed, err := consensusblocks.NewSignedBeaconBlock(sb)
	require.NoError(t, err)
	return signed
}

// wireEnvelopeGossipDeps fills nil validateEnvelopeGossip deps with an always-passing verifier.
func wireEnvelopeGossipDeps(t *testing.T, s *Server) {
	t.Helper()
	s.Blocker = &testutil.MockBlocker{BlockToReturn: gloasBlockWithBid(t, 100, util.GenerateTestSignedExecutionPayloadBid(100))}
	envRoot := bytesutil.ToBytes32(testSignedEnvelope().Message.BeaconBlockRoot)
	chain := &chainMock.ChainService{Root: envRoot[:], FinalizedCheckPoint: &ethpb.Checkpoint{}}
	if s.FinalizationFetcher == nil {
		s.FinalizationFetcher = chain
	}
	if s.HeadFetcher == nil {
		s.HeadFetcher = chain
	}
	if s.ForkchoiceFetcher == nil {
		s.ForkchoiceFetcher = chain
	}
	if s.SyncChecker == nil {
		s.SyncChecker = &mockSync.Sync{IsSyncing: false}
	}
	s.PayloadEnvelopeVerifier = func(_ interfaces.ROSignedExecutionPayloadEnvelope, _ []verification.Requirement) verification.ExecutionPayloadEnvelopeVerifier {
		return &mockEnvelopeVerifier{}
	}
}

func bareEnvelopeJSONBody(t *testing.T, signed *ethpb.SignedExecutionPayloadEnvelope) []byte {
	t.Helper()
	msg, err := structs.SignedExecutionPayloadEnvelopeFromConsensus(signed)
	require.NoError(t, err)
	body, err := json.Marshal(msg)
	require.NoError(t, err)
	return body
}

func TestGetExecutionPayloadEnvelope_AcceptsSlotID(t *testing.T) {
	ctx := t.Context()
	root := bytesutil.ToBytes32(bytesutil.PadTo([]byte("beacon-root"), 32))
	blockHash := bytesutil.ToBytes32(bytesutil.PadTo([]byte("block-hash"), 32))

	env := &ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload: &enginev1.ExecutionPayloadGloas{
				ParentHash:    bytesutil.PadTo([]byte("parent"), 32),
				FeeRecipient:  bytesutil.PadTo([]byte("fee"), 20),
				StateRoot:     bytesutil.PadTo([]byte("state"), 32),
				ReceiptsRoot:  bytesutil.PadTo([]byte("receipts"), 32),
				LogsBloom:     make([]byte, 256),
				PrevRandao:    bytesutil.PadTo([]byte("randao"), 32),
				BaseFeePerGas: bytesutil.PadTo([]byte{1}, 32),
				BlockHash:     blockHash[:],
				Transactions:  &enginev1.ProgressiveTransactionList{},
				Withdrawals:   []*enginev1.Withdrawal{},
				SlotNumber:    primitives.Slot(177),
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
			BuilderIndex:          primitives.BuilderIndex(42),
			BeaconBlockRoot:       root[:],
			ParentBeaconBlockRoot: bytesutil.PadTo([]byte("parent-beacon-root"), 32),
		},
		Signature: bytesutil.PadTo([]byte("sig"), 96),
	}
	hezeEnv := &ethpb.SignedExecutionPayloadEnvelopeHeze{
		Message: &ethpb.ExecutionPayloadEnvelopeHeze{
			Payload: env.Message.Payload,
			ExecutionRequests: &enginev1.ExecutionRequestsHeze{
				BuilderPqRegistrations: []*enginev1.BuilderPQRegistrationRequest{{
					SourceAddress: make([]byte, 20),
					BuilderPubkey: make([]byte, 48),
					PqData:        make([]byte, 40),
				}},
			},
			BuilderIndex:          env.Message.BuilderIndex,
			BeaconBlockRoot:       env.Message.BeaconBlockRoot,
			ParentBeaconBlockRoot: env.Message.ParentBeaconBlockRoot,
		},
		Signature: env.Signature,
	}

	izarEnv := &ethpb.SignedExecutionPayloadEnvelopeIzar{
		Message: &ethpb.ExecutionPayloadEnvelopeIzar{
			Payload:               env.Message.Payload,
			ExecutionRequests:     &enginev1.ExecutionRequestsIzar{},
			BuilderIndex:          env.Message.BuilderIndex,
			BeaconBlockRoot:       env.Message.BeaconBlockRoot,
			ParentBeaconBlockRoot: env.Message.ParentBeaconBlockRoot,
		},
		Signature: make([]byte, fieldparams.XMSSSignatureLength),
	}

	for fork, signed := range map[int]any{version.Gloas: env, version.Heze: hezeEnv, version.Izar: izarEnv} {
		t.Run(version.String(fork), func(t *testing.T) {
			beaconDB := dbTest.SetupDB(t)
			wrapped, err := consensusblocks.WrappedROSignedExecutionPayloadEnvelope(signed)
			require.NoError(t, err)
			require.NoError(t, beaconDB.SaveExecutionPayloadEnvelope(ctx, wrapped))

			reconstructor := &executiontesting.EngineClient{
				ExecutionPayloadByBlockHash: map[[32]byte]*enginev1.ExecutionPayload{
					blockHash: &enginev1.ExecutionPayload{
						ParentHash:    bytesutil.PadTo([]byte("parent"), 32),
						FeeRecipient:  bytesutil.PadTo([]byte("fee"), 20),
						StateRoot:     bytesutil.PadTo([]byte("state"), 32),
						ReceiptsRoot:  bytesutil.PadTo([]byte("receipts"), 32),
						LogsBloom:     make([]byte, 256),
						PrevRandao:    bytesutil.PadTo([]byte("randao"), 32),
						BaseFeePerGas: bytesutil.PadTo([]byte{1}, 32),
						BlockHash:     blockHash[:],
						Transactions:  [][]byte{},
					},
				},
			}

			chain := &chainMock.ChainService{
				FinalizedRoots:  map[[32]byte]bool{},
				OptimisticRoots: map[[32]byte]bool{},
			}
			s := &Server{
				BeaconDB:               beaconDB,
				Blocker:                &testutil.MockBlocker{RootToReturn: root},
				ExecutionReconstructor: reconstructor,
				OptimisticModeFetcher:  chain,
				FinalizationFetcher:    chain,
			}

			req := httptest.NewRequest(http.MethodGet, "http://example.com/eth/v1/beacon/execution_payload_envelope/{block_id}", nil)
			req.SetPathValue("block_id", "177")
			w := httptest.NewRecorder()
			w.Body = &bytes.Buffer{}

			s.GetExecutionPayloadEnvelope(w, req)
			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, version.String(fork), w.Header().Get("Eth-Consensus-Version"))
		})
	}
}

func TestGetExecutionPayloadEnvelope_BlockNotFound(t *testing.T) {
	s := &Server{
		Blocker: &testutil.MockBlocker{
			ErrorToReturn: lookup.NewBlockNotFoundError("missing block"),
		},
	}

	req := httptest.NewRequest(http.MethodGet, "http://example.com/eth/v1/beacon/execution_payload_envelope/{block_id}", nil)
	req.SetPathValue("block_id", "not-a-root")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.GetExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, true, bytes.Contains(w.Body.Bytes(), []byte("Block not found")))
}

func testSignedEnvelope() *ethpb.SignedExecutionPayloadEnvelope {
	return &ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload: &enginev1.ExecutionPayloadGloas{
				ParentHash:    bytesutil.PadTo([]byte("parent"), 32),
				FeeRecipient:  bytesutil.PadTo([]byte("fee"), 20),
				StateRoot:     bytesutil.PadTo([]byte("state"), 32),
				ReceiptsRoot:  bytesutil.PadTo([]byte("receipts"), 32),
				LogsBloom:     make([]byte, 256),
				PrevRandao:    bytesutil.PadTo([]byte("randao"), 32),
				BaseFeePerGas: bytesutil.PadTo([]byte{1}, 32),
				BlockHash:     bytesutil.PadTo([]byte("blockhash"), 32),
				Transactions:  &enginev1.ProgressiveTransactionList{},
				Withdrawals:   []*enginev1.Withdrawal{},
				SlotNumber:    primitives.Slot(100),
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
			BuilderIndex:          primitives.BuilderIndex(42),
			BeaconBlockRoot:       bytesutil.PadTo([]byte("beacon-root"), 32),
			ParentBeaconBlockRoot: bytesutil.PadTo([]byte("parent-beacon-root"), 32),
		},
		Signature: bytesutil.PadTo([]byte("sig"), 96),
	}
}

// Stateful: body is the bare signed envelope; BN attaches cached blobs and KZG proofs.
func TestPublishExecutionPayloadEnvelope_StatefulBareEnvelope_OK(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	signed := testSignedEnvelope()

	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(
		gomock.Any(), gomock.Any(),
	).Return(&emptypb.Empty{}, nil)

	body := bareEnvelopeJSONBody(t, signed)

	s := &Server{
		V1Alpha1ValidatorServer: v1alpha1Server,
	}
	wireEnvelopeGossipDeps(t, s)
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(body))
	req.Header.Set(api.VersionHeader, version.String(version.Gloas))
	req.Header.Set(api.BlobDataIncludedHeader, "false")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.PublishExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusOK, w.Code)
}

// Missing Eth-Blob-Data-Included header must be a 400.
func TestPublishExecutionPayloadEnvelope_MissingBlobDataHeader(t *testing.T) {
	s := &Server{SyncChecker: &mockSync.Sync{IsSyncing: false}}
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader([]byte("{}")))
	req.Header.Set(api.VersionHeader, version.String(version.Gloas))
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.PublishExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, true, bytes.Contains(w.Body.Bytes(), []byte(api.BlobDataIncludedHeader)))
}

func TestPublishExecutionPayloadEnvelope_Syncing(t *testing.T) {
	s := &Server{
		SyncChecker:           &mockSync.Sync{IsSyncing: true},
		HeadFetcher:           &chainMock.ChainService{},
		TimeFetcher:           &chainMock.ChainService{},
		OptimisticModeFetcher: &chainMock.ChainService{},
	}
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader([]byte("{}")))
	req.Header.Set(api.VersionHeader, version.String(version.Gloas))
	req.Header.Set(api.BlobDataIncludedHeader, "true")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.PublishExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestPublishExecutionPayloadEnvelope_InvalidBody(t *testing.T) {
	s := &Server{SyncChecker: &mockSync.Sync{IsSyncing: false}}
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader([]byte("not json")))
	req.Header.Set(api.VersionHeader, version.String(version.Gloas))
	req.Header.Set(api.BlobDataIncludedHeader, "true")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.PublishExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestPublishExecutionPayloadEnvelope_StatelessContents_NoBlobs(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	signed := testSignedEnvelope()
	contents, err := structs.SignedExecutionPayloadEnvelopeContentsFromConsensus(signed, nil, nil)
	require.NoError(t, err)
	body, err := json.Marshal(contents)
	require.NoError(t, err)

	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(
		gomock.Any(), gomock.Any(),
	).Return(&emptypb.Empty{}, nil)

	// With no blobs in the request, the sidecar broadcast/receive branch is
	// skipped, so the handler does not need a Broadcaster or DataColumnReceiver.
	s := &Server{V1Alpha1ValidatorServer: v1alpha1Server}
	wireEnvelopeGossipDeps(t, s)
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(body))
	req.Header.Set(api.VersionHeader, version.String(version.Gloas))
	req.Header.Set(api.BlobDataIncludedHeader, "true")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.PublishExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusOK, w.Code)
}

// statelessContentsBody builds a SignedExecutionPayloadEnvelopeContents JSON
// body with real blobs+proofs, returning the body bytes and the signed
// envelope used to construct it.
func statelessContentsBody(t *testing.T, blobCount int) ([]byte, *ethpb.SignedExecutionPayloadEnvelope) {
	t.Helper()
	require.NoError(t, kzg.Start())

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

	signed := testSignedEnvelope()
	contents, err := structs.SignedExecutionPayloadEnvelopeContentsFromConsensus(signed, flatProofs, flatBlobs)
	require.NoError(t, err)
	body, err := json.Marshal(contents)
	require.NoError(t, err)
	return body, signed
}

func TestPublishExecutionPayloadEnvelope_StatelessContents_WithBlobs(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	body, _ := statelessContentsBody(t, 2)

	ctrl := gomock.NewController(t)
	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(
		gomock.Any(), gomock.Any(),
	).Return(&emptypb.Empty{}, nil)

	s := &Server{
		V1Alpha1ValidatorServer: v1alpha1Server,
		Broadcaster:             &mockp2p.MockBroadcaster{},
		DataColumnReceiver:      &chainMock.ChainService{},
	}
	wireEnvelopeGossipDeps(t, s)
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(body))
	req.Header.Set(api.VersionHeader, version.String(version.Gloas))
	req.Header.Set(api.BlobDataIncludedHeader, "true")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.PublishExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusOK, w.Code)
}

func TestPublishExecutionPayloadEnvelope_ServerError(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)

	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(
		gomock.Any(), gomock.Any(),
	).Return(nil, status.Error(codes.Internal, "broadcast failed"))

	signed := testSignedEnvelope()
	body := bareEnvelopeJSONBody(t, signed)

	s := &Server{
		V1Alpha1ValidatorServer: v1alpha1Server,
	}
	wireEnvelopeGossipDeps(t, s)
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(body))
	req.Header.Set(api.VersionHeader, version.String(version.Gloas))
	req.Header.Set(api.BlobDataIncludedHeader, "false")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.PublishExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusInternalServerError, w.Code)
}

// SSZ stateful: send the bare SignedExecutionPayloadEnvelope, header=false.
func TestPublishExecutionPayloadEnvelope_SSZ_StatefulBareEnvelope(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	signed := testSignedEnvelope()
	sszBody, err := signed.MarshalSSZ()
	require.NoError(t, err)

	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(
		gomock.Any(), gomock.Any(),
	).Return(&emptypb.Empty{}, nil)

	s := &Server{
		V1Alpha1ValidatorServer: v1alpha1Server,
	}
	wireEnvelopeGossipDeps(t, s)
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(sszBody))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(api.VersionHeader, version.String(version.Gloas))
	req.Header.Set(api.BlobDataIncludedHeader, "false")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.PublishExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusOK, w.Code)
}

// Stateful publish with no cached blobs/proofs: the v1alpha1 server's
// FailedPrecondition must surface as the spec 400.
func TestPublishExecutionPayloadEnvelope_StatefulBareEnvelope_CacheMiss(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	signed := testSignedEnvelope()
	sszBody, err := signed.MarshalSSZ()
	require.NoError(t, err)

	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(
		gomock.Any(), gomock.Any(),
	).Return(nil, status.Error(codes.FailedPrecondition,
		"envelope without blob data was submitted but the beacon node has no cached blobs and KZG proofs"))

	s := &Server{
		V1Alpha1ValidatorServer: v1alpha1Server,
	}
	wireEnvelopeGossipDeps(t, s)
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(sszBody))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(api.VersionHeader, version.String(version.Gloas))
	req.Header.Set(api.BlobDataIncludedHeader, "false")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.PublishExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, true, bytes.Contains(w.Body.Bytes(), []byte("no cached blobs and KZG proofs")))
}

func TestPublishExecutionPayloadEnvelope_SSZ_Contents(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	signed := testSignedEnvelope()
	contents := &ethpb.SignedExecutionPayloadEnvelopeContents{
		SignedExecutionPayloadEnvelope: signed,
	}
	sszBody, err := contents.MarshalSSZ()
	require.NoError(t, err)

	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(
		gomock.Any(), gomock.Any(),
	).Return(&emptypb.Empty{}, nil)

	s := &Server{V1Alpha1ValidatorServer: v1alpha1Server}
	wireEnvelopeGossipDeps(t, s)
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(sszBody))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(api.VersionHeader, version.String(version.Gloas))
	req.Header.Set(api.BlobDataIncludedHeader, "true")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.PublishExecutionPayloadEnvelope(w, req)
	require.Equal(t, http.StatusOK, w.Code)
}

func TestPublishExecutionPayloadEnvelope_BroadcastValidation(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	signed := testSignedEnvelope()
	envRoot := bytesutil.ToBytes32(signed.Message.BeaconBlockRoot)
	envSlot := primitives.Slot(signed.Message.Payload.SlotNumber)
	body := bareEnvelopeJSONBody(t, signed)

	// State that fails gloas.VerifyExecutionPayloadEnvelope (slot mismatch is
	// enough). Lets us exercise the consensus path and assert it actually runs.
	failingState, err := util.NewBeaconStateGloas()
	require.NoError(t, err)

	otherRoot := bytesutil.ToBytes32(bytesutil.PadTo([]byte("other-root"), 32))

	cases := []struct {
		name              string
		query             string
		headRoot          [32]byte
		headState         state.BeaconState
		headStateErr      error
		canonicalAtEnvSlt *[32]byte // nil → CanonicalNodeAtSlot returns a zero root
		expectPublish     bool
		expectedStatus    int
		expectedBody      string
	}{
		{name: "default (gossip)", query: "", headRoot: envRoot, expectPublish: true, expectedStatus: http.StatusOK},
		{name: "explicit gossip", query: "?broadcast_validation=gossip", headRoot: envRoot, expectPublish: true, expectedStatus: http.StatusOK},
		{
			name:           "consensus envRoot not head",
			query:          "?broadcast_validation=consensus",
			headRoot:       otherRoot,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   "is not canonical head",
		},
		{
			name:           "consensus verification fails",
			query:          "?broadcast_validation=consensus",
			headRoot:       envRoot,
			headState:      failingState,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   "consensus validation failed",
		},
		{
			name:              "consensus_and_equivocation equivocation detected",
			query:             "?broadcast_validation=consensus_and_equivocation",
			canonicalAtEnvSlt: &otherRoot,
			expectedStatus:    http.StatusBadRequest,
			expectedBody:      "block is equivocated",
		},
		{
			name:           "consensus_and_equivocation no equivocation runs consensus check",
			query:          "?broadcast_validation=consensus_and_equivocation",
			headRoot:       envRoot,
			headState:      failingState,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   "consensus validation failed",
		},
		{
			name:           "consensus head state error is internal",
			query:          "?broadcast_validation=consensus",
			headRoot:       envRoot,
			headStateErr:   errors.New("state unavailable"),
			expectedStatus: http.StatusInternalServerError,
			expectedBody:   "could not get head state",
		},
		{
			name:           "invalid value",
			query:          "?broadcast_validation=bogus",
			expectedStatus: http.StatusBadRequest,
			expectedBody:   "invalid broadcast_validation value",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
			if tc.expectPublish {
				v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(
					gomock.Any(), gomock.Any(),
				).Return(&emptypb.Empty{}, nil)
			}

			chainSvc := &chainMock.ChainService{
				Root:                tc.headRoot[:],
				State:               tc.headState,
				HeadStateErr:        tc.headStateErr,
				FinalizedCheckPoint: &ethpb.Checkpoint{},
			}
			if tc.canonicalAtEnvSlt != nil {
				chainSvc.MockCanonicalRoots = map[primitives.Slot][32]byte{envSlot: *tc.canonicalAtEnvSlt}
				// full=false mirrors the wall clock slot case; the root alone must trip the check.
				chainSvc.MockCanonicalFull = map[primitives.Slot]bool{envSlot: false}
			}
			s := &Server{
				V1Alpha1ValidatorServer: v1alpha1Server,
				ForkchoiceFetcher:       chainSvc,
				HeadFetcher:             chainSvc,
				FinalizationFetcher:     chainSvc,
			}
			wireEnvelopeGossipDeps(t, s)
			req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope"+tc.query, bytes.NewReader(body))
			req.Header.Set(api.VersionHeader, version.String(version.Gloas))
			req.Header.Set(api.BlobDataIncludedHeader, "false")
			w := httptest.NewRecorder()
			w.Body = &bytes.Buffer{}

			s.PublishExecutionPayloadEnvelope(w, req)
			require.Equal(t, tc.expectedStatus, w.Code)
			if tc.expectedBody != "" {
				assert.Equal(t, true, bytes.Contains(w.Body.Bytes(), []byte(tc.expectedBody)))
			}
		})
	}
}

// Each REJECT-class gossip condition must 400 and suppress the broadcast.
func TestPublishExecutionPayloadEnvelope_GossipValidation(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	signed := testSignedEnvelope()
	envSlot := primitives.Slot(signed.Message.Payload.SlotNumber)

	matchingBid := func(env *ethpb.SignedExecutionPayloadEnvelope) *ethpb.SignedExecutionPayloadBid {
		bid := util.GenerateTestSignedExecutionPayloadBid(envSlot)
		bid.Message.BuilderIndex = env.Message.BuilderIndex
		bid.Message.BlockHash = env.Message.Payload.BlockHash
		reqRoot, err := env.Message.ExecutionRequests.HashTreeRoot()
		require.NoError(t, err)
		bid.Message.ExecutionRequestsRoot = reqRoot[:]
		return bid
	}

	oversizedRequests := testSignedEnvelope()
	for range params.BeaconConfig().MaxBuilderDepositRequestsPerPayload + 1 {
		oversizedRequests.Message.ExecutionRequests.BuilderDeposits = append(oversizedRequests.Message.ExecutionRequests.BuilderDeposits, &enginev1.BuilderDepositRequest{
			Pubkey:                make([]byte, 48),
			WithdrawalCredentials: make([]byte, 32),
			Signature:             make([]byte, 96),
		})
	}
	oversizedWithdrawals := testSignedEnvelope()
	for range params.BeaconConfig().MaxWithdrawalsPerPayload + 1 {
		oversizedWithdrawals.Message.Payload.Withdrawals = append(oversizedWithdrawals.Message.Payload.Withdrawals, &enginev1.Withdrawal{
			Address: make([]byte, 20),
		})
	}

	headState, err := util.NewBeaconStateGloas()
	require.NoError(t, err)

	envRoot := bytesutil.ToBytes32(signed.Message.BeaconBlockRoot)

	cases := []struct {
		name         string
		signed       *ethpb.SignedExecutionPayloadEnvelope // defaults to the shared envelope
		sszBody      bool                                  // bare-envelope SSZ body instead of JSON contents
		blocker      *testutil.MockBlocker
		headRoot     [32]byte // defaults to envRoot when zero
		expectedBody string
	}{
		{
			name:         "unknown block root",
			blocker:      &testutil.MockBlocker{ErrorToReturn: lookup.NewBlockNotFoundError("missing")},
			expectedBody: "envelope beacon block root is unknown",
		},
		{
			name:         "envelope block root not head",
			blocker:      &testutil.MockBlocker{BlockToReturn: gloasBlockWithBid(t, envSlot, matchingBid(signed))},
			headRoot:     bytesutil.ToBytes32(bytesutil.PadTo([]byte("other-head"), 32)),
			expectedBody: "is not canonical head",
		},
		{
			name:         "slot mismatch",
			blocker:      &testutil.MockBlocker{BlockToReturn: gloasBlockWithBid(t, envSlot.Add(1), util.GenerateTestSignedExecutionPayloadBid(envSlot))},
			expectedBody: "envelope slot does not match block slot",
		},
		{
			// GenerateTestSignedExecutionPayloadBid uses builder index 1; the envelope uses 42.
			name:         "builder mismatch",
			blocker:      &testutil.MockBlocker{BlockToReturn: gloasBlockWithBid(t, envSlot, util.GenerateTestSignedExecutionPayloadBid(envSlot))},
			expectedBody: "builder index does not match",
		},
		{
			name: "payload hash mismatch",
			blocker: &testutil.MockBlocker{BlockToReturn: gloasBlockWithBid(t, envSlot, func() *ethpb.SignedExecutionPayloadBid {
				bid := matchingBid(signed)
				bid.Message.BlockHash = bytesutil.PadTo([]byte("other-hash"), 32)
				return bid
			}())},
			expectedBody: "block hash does not match",
		},
		{
			name: "execution requests root mismatch",
			blocker: &testutil.MockBlocker{BlockToReturn: gloasBlockWithBid(t, envSlot, func() *ethpb.SignedExecutionPayloadBid {
				bid := matchingBid(signed)
				bid.Message.ExecutionRequestsRoot = make([]byte, 32)
				return bid
			}())},
			expectedBody: "execution requests root does not match",
		},
		{
			// JSON decoding bounds the request lists in ToConsensus, and SSZ decoding
			// enforces the same limits in UnmarshalSSZ, so an oversized body is
			// rejected before gossip validation and must still 400.
			name:         "execution requests over limit",
			signed:       oversizedRequests,
			sszBody:      true,
			blocker:      &testutil.MockBlocker{BlockToReturn: gloasBlockWithBid(t, envSlot, matchingBid(oversizedRequests))},
			expectedBody: ssz.ErrListTooBig.Error(),
		},
		{
			name:         "withdrawals over limit",
			signed:       oversizedWithdrawals,
			sszBody:      true,
			blocker:      &testutil.MockBlocker{BlockToReturn: gloasBlockWithBid(t, envSlot, matchingBid(oversizedWithdrawals))},
			expectedBody: ssz.ErrListTooBig.Error(),
		},
		{
			// Bid-consistent envelope with a garbage signature must fail the final check.
			name:         "invalid signature",
			blocker:      &testutil.MockBlocker{BlockToReturn: gloasBlockWithBid(t, envSlot, matchingBid(signed))},
			expectedBody: "gossip validation failed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			signedEnv := tc.signed
			if signedEnv == nil {
				signedEnv = signed
			}
			var body []byte
			if tc.sszBody {
				var err error
				body, err = signedEnv.MarshalSSZ()
				require.NoError(t, err)
			} else {
				contents, err := structs.SignedExecutionPayloadEnvelopeContentsFromConsensus(signedEnv, nil, nil)
				require.NoError(t, err)
				body, err = json.Marshal(contents)
				require.NoError(t, err)
			}

			headRoot := tc.headRoot
			if headRoot == ([32]byte{}) {
				headRoot = envRoot
			}
			chainSvc := &chainMock.ChainService{Root: headRoot[:], State: headState}
			s := &Server{
				Blocker:                 tc.blocker,
				HeadFetcher:             chainSvc,
				ForkchoiceFetcher:       chainSvc,
				SyncChecker:             &mockSync.Sync{IsSyncing: false},
				PayloadEnvelopeVerifier: verification.NewEnvelopeVerifier,
			}
			req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(body))
			req.Header.Set(api.VersionHeader, version.String(version.Gloas))
			if tc.sszBody {
				req.Header.Set(api.BlobDataIncludedHeader, "false")
				req.Header.Set("Content-Type", "application/octet-stream")
			} else {
				req.Header.Set(api.BlobDataIncludedHeader, "true")
			}
			w := httptest.NewRecorder()
			w.Body = &bytes.Buffer{}

			s.PublishExecutionPayloadEnvelope(w, req)
			require.Equal(t, http.StatusBadRequest, w.Code)
			assert.Equal(t, true, bytes.Contains(w.Body.Bytes(), []byte(tc.expectedBody)))
		})
	}
}

func TestPublishExecutionPayloadEnvelope_Heze(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	gloas := testSignedEnvelope()
	requests := gloas.Message.ExecutionRequests.Heze()
	requests.BuilderPqRegistrations = []*enginev1.BuilderPQRegistrationRequest{{
		SourceAddress: bytesutil.PadTo([]byte("address"), 20),
		BuilderPubkey: bytesutil.PadTo([]byte("pubkey"), 48),
		PqData:        bytesutil.PadTo([]byte("pq"), 40),
	}}
	signed := &ethpb.SignedExecutionPayloadEnvelopeHeze{
		Message: &ethpb.ExecutionPayloadEnvelopeHeze{
			Payload:               gloas.Message.Payload,
			ExecutionRequests:     requests,
			BuilderIndex:          gloas.Message.BuilderIndex,
			BeaconBlockRoot:       gloas.Message.BeaconBlockRoot,
			ParentBeaconBlockRoot: gloas.Message.ParentBeaconBlockRoot,
		},
		Signature: gloas.Signature,
	}
	sszBody, err := signed.MarshalSSZ()
	require.NoError(t, err)
	jsonBody, err := structs.SignedExecutionPayloadEnvelopeJSON(signed)
	require.NoError(t, err)
	contents := &ethpb.SignedExecutionPayloadEnvelopeContentsHeze{SignedExecutionPayloadEnvelope: signed}
	contentsSSZ, err := contents.MarshalSSZ()
	require.NoError(t, err)

	tests := []struct {
		name         string
		body         []byte
		ssz          bool
		blobIncluded bool
	}{
		{"json", jsonBody, false, false},
		{"ssz", sszBody, true, false},
		{"ssz contents", contentsSSZ, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
			v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, in *ethpb.GenericSignedExecutionPayloadEnvelope) (*emptypb.Empty, error) {
					got := in.GetSignedEnvelopeHeze()
					if tt.blobIncluded {
						got = in.GetContentsHeze().GetSignedExecutionPayloadEnvelope()
					}
					require.DeepEqual(t, signed, got)
					return &emptypb.Empty{}, nil
				})
			s := &Server{V1Alpha1ValidatorServer: v1alpha1Server}
			wireEnvelopeGossipDeps(t, s)
			req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(tt.body))
			if tt.ssz {
				req.Header.Set("Content-Type", "application/octet-stream")
			}
			req.Header.Set(api.VersionHeader, version.String(version.Heze))
			req.Header.Set(api.BlobDataIncludedHeader, strconv.FormatBool(tt.blobIncluded))
			w := httptest.NewRecorder()
			w.Body = &bytes.Buffer{}
			s.PublishExecutionPayloadEnvelope(w, req)
			require.Equal(t, http.StatusOK, w.Code)
		})
	}

	t.Run("a heze body under the gloas version is rejected", func(t *testing.T) {
		s := &Server{}
		wireEnvelopeGossipDeps(t, s)
		req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(sszBody))
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set(api.VersionHeader, version.String(version.Gloas))
		req.Header.Set(api.BlobDataIncludedHeader, "false")
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		s.PublishExecutionPayloadEnvelope(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
	})
}
