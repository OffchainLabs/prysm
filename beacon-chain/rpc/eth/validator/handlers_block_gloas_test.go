package validator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	blockchainTesting "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	rewardtesting "github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/rewards/testing"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls/common"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	mock2 "github.com/OffchainLabs/prysm/v7/testing/mock"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/mock/gomock"
)

var (
	testRandao   = "0x1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505cc411d61252fb6cb3fa0017b679f8bb2305b26a285fa2737f175668d0dff91cc1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505"
	testGraffiti = "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
)

// produceV4Request builds the produce POST with a neutral BuilderConfig body.
func produceV4Request(t *testing.T, target string) *http.Request {
	cfgJSON, err := json.Marshal(structs.BuilderConfigFromConsensus(&eth.BuilderConfig{BuilderBoostFactor: 100}))
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(cfgJSON))
	request.Header.Set(api.VersionHeader, version.String(version.Gloas))
	return request
}

func testEnvelope() *eth.ExecutionPayloadEnvelope {
	return &eth.ExecutionPayloadEnvelope{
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
		BuilderIndex:          0,
		BeaconBlockRoot:       make([]byte, 32),
		ParentBeaconBlockRoot: make([]byte, 32),
	}
}

func gloasGenericBlock() *eth.GenericBeaconBlock {
	return gloasGenericBlockWithBuilder(params.BeaconConfig().BuilderIndexSelfBuild)
}

func gloasGenericBlockWithBuilder(builderIndex primitives.BuilderIndex) *eth.GenericBeaconBlock {
	blk := util.NewBeaconBlockGloas().Block
	blk.Body.SignedExecutionPayloadBid.Message.BuilderIndex = builderIndex
	return &eth.GenericBeaconBlock{
		Block: &eth.GenericBeaconBlock_Gloas{Gloas: blk},
	}
}

// gloasGenericBlockContents mirrors a self-built block: the producer bundles the envelope inline.
func gloasGenericBlockContents() *eth.GenericBeaconBlock {
	return &eth.GenericBeaconBlock{
		Block: &eth.GenericBeaconBlock_GloasContents{
			GloasContents: &eth.BeaconBlockContentsGloas{
				Block:                    util.NewBeaconBlockGloas().Block,
				ExecutionPayloadEnvelope: testEnvelope(),
			},
		},
	}
}

func TestProduceBlockV4_IncludePayloadTrue(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	contents := gloasGenericBlockContents()
	contents.PayloadValue = "12345"
	v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).Return(contents, nil)

	server := &Server{
		V1Alpha1Server:        v1alpha1Server,
		SyncChecker:           &mockSync.Sync{IsSyncing: false},
		OptimisticModeFetcher: &blockchainTesting.ChainService{},
		BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
	}
	request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=true", testRandao, testGraffiti))
	request.SetPathValue("slot", "1")
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	server.ProduceBlockV4(writer, request)
	assert.Equal(t, http.StatusOK, writer.Code)

	var resp structs.ProduceBlockV4Response
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
	assert.Equal(t, "gloas", resp.Version)
	assert.Equal(t, true, resp.ExecutionPayloadIncluded)
	assert.Equal(t, "12345", resp.ExecutionPayloadValue)
	assert.Equal(t, "10000000000", resp.ConsensusBlockValue)

	var blockContents structs.BlockContentsGloas
	require.NoError(t, json.Unmarshal(resp.Data, &blockContents))
	assert.NotNil(t, blockContents.Block)
	assert.NotNil(t, blockContents.ExecutionPayloadEnvelope)

	require.Equal(t, "gloas", writer.Header().Get(api.VersionHeader))
	require.Equal(t, "12345", writer.Header().Get(api.ExecutionPayloadValueHeader))
	require.Equal(t, "10000000000", writer.Header().Get(api.ConsensusBlockValueHeader))
	require.Equal(t, "true", writer.Header().Get(api.ExecutionPayloadIncludedHeader))
}

// TestProduceBlockV4_IncludePayloadTrue_WithBlobs covers the blob path: the producer bundles
// raw blobs and flat KZG proofs in GloasContents, which the v4 response embeds in the body.
func TestProduceBlockV4_IncludePayloadTrue_WithBlobs(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	const blobCount = 2
	blobs := make([][]byte, blobCount)
	for i := range blobs {
		blobs[i] = []byte{byte(i + 1)}
	}
	proofs := make([][]byte, blobCount*fieldparams.NumberOfColumns)
	for i := range proofs {
		proofs[i] = make([]byte, 48)
	}

	contents := gloasGenericBlockContents()
	gc := contents.Block.(*eth.GenericBeaconBlock_GloasContents).GloasContents
	gc.Blobs = blobs
	gc.KzgProofs = proofs

	ctrl := gomock.NewController(t)
	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).Return(contents, nil)

	server := &Server{
		V1Alpha1Server:        v1alpha1Server,
		SyncChecker:           &mockSync.Sync{IsSyncing: false},
		OptimisticModeFetcher: &blockchainTesting.ChainService{},
		BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
	}

	request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=true", testRandao, testGraffiti))
	request.SetPathValue("slot", "1")
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	server.ProduceBlockV4(writer, request)
	require.Equal(t, http.StatusOK, writer.Code)

	var resp structs.ProduceBlockV4Response
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
	var blockContents structs.BlockContentsGloas
	require.NoError(t, json.Unmarshal(resp.Data, &blockContents))
	require.Equal(t, blobCount, len(blockContents.Blobs))
	require.Equal(t, blobCount*fieldparams.NumberOfColumns, len(blockContents.KzgProofs))
}

func TestProduceBlockV4_IncludePayloadFalse(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).Return(gloasGenericBlock(), nil)

	server := &Server{
		V1Alpha1Server:        v1alpha1Server,
		SyncChecker:           &mockSync.Sync{IsSyncing: false},
		OptimisticModeFetcher: &blockchainTesting.ChainService{},
		BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
	}
	request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=false", testRandao, testGraffiti))
	request.SetPathValue("slot", "1")
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	server.ProduceBlockV4(writer, request)
	assert.Equal(t, http.StatusOK, writer.Code)

	var resp structs.ProduceBlockV4Response
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
	assert.Equal(t, "gloas", resp.Version)
	assert.Equal(t, false, resp.ExecutionPayloadIncluded)

	var block structs.BeaconBlockGloas
	require.NoError(t, json.Unmarshal(resp.Data, &block))
	assert.NotNil(t, block.Body)

	require.Equal(t, "gloas", writer.Header().Get(api.VersionHeader))
	// Producer set no payload value: the response must still carry a numeric value.
	require.Equal(t, "0", resp.ExecutionPayloadValue)
	require.Equal(t, "0", writer.Header().Get(api.ExecutionPayloadValueHeader))
	require.Equal(t, "false", writer.Header().Get(api.ExecutionPayloadIncludedHeader))
}

// An external builder bid returns only the block, even with include_payload=true.
func TestProduceBlockV4_BuilderBidExcludesPayload(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	// External builder bid: the producer returns the block alone (no inline contents), so the payload is excluded.
	builderBlock := gloasGenericBlockWithBuilder(3)
	builderBlock.PayloadValue = "2000000000000"
	v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).Return(builderBlock, nil)

	server := &Server{
		V1Alpha1Server:        v1alpha1Server,
		SyncChecker:           &mockSync.Sync{IsSyncing: false},
		OptimisticModeFetcher: &blockchainTesting.ChainService{},
		BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
	}
	request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=true", testRandao, testGraffiti))
	request.SetPathValue("slot", "1")
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	server.ProduceBlockV4(writer, request)
	require.Equal(t, http.StatusOK, writer.Code)

	var resp structs.ProduceBlockV4Response
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
	assert.Equal(t, false, resp.ExecutionPayloadIncluded)
	assert.Equal(t, "2000000000000", resp.ExecutionPayloadValue)
	require.Equal(t, "2000000000000", writer.Header().Get(api.ExecutionPayloadValueHeader))
	require.Equal(t, "false", writer.Header().Get(api.ExecutionPayloadIncludedHeader))

	var block structs.BeaconBlockGloas
	require.NoError(t, json.Unmarshal(resp.Data, &block))
	assert.NotNil(t, block.Body)
}

func TestProduceBlockV4_PreGloasSlotRejected(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 100
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	server := &Server{
		V1Alpha1Server:        v1alpha1Server,
		SyncChecker:           &mockSync.Sync{IsSyncing: false},
		OptimisticModeFetcher: &blockchainTesting.ChainService{},
	}
	request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=true", testRandao, testGraffiti))
	request.SetPathValue("slot", "1")
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	server.ProduceBlockV4(writer, request)
	assert.Equal(t, http.StatusBadRequest, writer.Code)
	assert.StringContains(t, "only supported for Gloas", writer.Body.String())
}

func TestProduceBlockV4_Syncing(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	chainService := &blockchainTesting.ChainService{}
	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	server := &Server{
		V1Alpha1Server:        v1alpha1Server,
		SyncChecker:           &mockSync.Sync{IsSyncing: true},
		HeadFetcher:           chainService,
		TimeFetcher:           chainService,
		OptimisticModeFetcher: chainService,
	}
	request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=true", testRandao, testGraffiti))
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	server.ProduceBlockV4(writer, request)
	assert.Equal(t, http.StatusServiceUnavailable, writer.Code)
}

func TestProduceBlockV4_SSZ_IncludePayloadTrue(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).Return(gloasGenericBlockContents(), nil)

	server := &Server{
		V1Alpha1Server:        v1alpha1Server,
		SyncChecker:           &mockSync.Sync{IsSyncing: false},
		OptimisticModeFetcher: &blockchainTesting.ChainService{},
		BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
	}
	request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=true", testRandao, testGraffiti))
	request.SetPathValue("slot", "1")
	request.Header.Set("Accept", "application/octet-stream")
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	server.ProduceBlockV4(writer, request)
	assert.Equal(t, http.StatusOK, writer.Code)
	assert.Equal(t, "application/octet-stream", writer.Header().Get("Content-Type"))
	assert.Equal(t, true, writer.Body.Len() > 0)
}

// GET returns the full envelope SSZ that must roundtrip with a matching HTR.
func TestExecutionPayloadEnvelope_SSZ(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	envelope := testEnvelope()
	envelopeCache := cache.NewExecutionPayloadEnvelopeCache()
	envelopeCache.Set(&cache.ExecutionPayloadContents{Envelope: envelope})
	server := &Server{ExecutionPayloadEnvelopeCache: envelopeCache}
	bbrHex := hexutil.Encode(envelope.BeaconBlockRoot)
	request := httptest.NewRequest(http.MethodGet, "http://foo.example/eth/v1/validator/execution_payload_envelope/1/"+bbrHex, nil)
	request.SetPathValue("slot", "1")
	request.SetPathValue("beacon_block_root", bbrHex)
	request.Header.Set("Accept", "application/octet-stream")
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	server.ExecutionPayloadEnvelope(writer, request)
	assert.Equal(t, http.StatusOK, writer.Code)
	assert.Equal(t, "application/octet-stream", writer.Header().Get("Content-Type"))
	assert.Equal(t, version.String(version.Gloas), writer.Header().Get("Eth-Consensus-Version"))

	decoded := &eth.ExecutionPayloadEnvelope{}
	require.NoError(t, decoded.UnmarshalSSZ(writer.Body.Bytes()))
	wantHTR, err := envelope.HashTreeRoot()
	require.NoError(t, err)
	gotHTR, err := decoded.HashTreeRoot()
	require.NoError(t, err)
	assert.Equal(t, wantHTR, gotHTR)
}

func TestExecutionPayloadEnvelope_BeaconBlockRootMismatch(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	envelope := testEnvelope()
	envelopeCache := cache.NewExecutionPayloadEnvelopeCache()
	envelopeCache.Set(&cache.ExecutionPayloadContents{Envelope: envelope})
	server := &Server{ExecutionPayloadEnvelopeCache: envelopeCache}
	requested := make([]byte, 32)
	requested[0] = 1 // differs from the cached envelope's zero root
	bbrHex := hexutil.Encode(requested)
	request := httptest.NewRequest(http.MethodGet, "http://foo.example/eth/v1/validator/execution_payload_envelope/1/"+bbrHex, nil)
	request.SetPathValue("slot", "1")
	request.SetPathValue("beacon_block_root", bbrHex)
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	server.ExecutionPayloadEnvelope(writer, request)
	assert.Equal(t, http.StatusNotFound, writer.Code)
	assert.StringContains(t, "does not match", writer.Body.String())
}

func TestExecutionPayloadEnvelope_Heze(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	envelope := consensusblocks.ExecutionPayloadEnvelopeHezeFromGloas(testEnvelope(), []*enginev1.OmissionClaim{
		{TransactionHash: bytes.Repeat([]byte{0x0c}, 32), EvaluationIndex: 3},
	})
	envelopeCache := cache.NewExecutionPayloadEnvelopeCache()
	envelopeCache.Set(&cache.ExecutionPayloadContents{EnvelopeHeze: envelope})
	server := &Server{ExecutionPayloadEnvelopeCache: envelopeCache}
	get := func(root []byte) *httptest.ResponseRecorder {
		bbrHex := hexutil.Encode(root)
		request := httptest.NewRequest(http.MethodGet, "http://foo.example/eth/v1/validator/execution_payload_envelope/1/"+bbrHex, nil)
		request.SetPathValue("slot", "1")
		request.SetPathValue("beacon_block_root", bbrHex)
		request.Header.Set("Accept", "application/octet-stream")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ExecutionPayloadEnvelope(writer, request)
		return writer
	}

	t.Run("cached envelope", func(t *testing.T) {
		writer := get(envelope.BeaconBlockRoot)
		require.Equal(t, http.StatusOK, writer.Code)
		assert.Equal(t, version.String(version.Heze), writer.Header().Get("Eth-Consensus-Version"))
		decoded := &eth.ExecutionPayloadEnvelopeHeze{}
		require.NoError(t, decoded.UnmarshalSSZ(writer.Body.Bytes()))
		wantHTR, err := envelope.HashTreeRoot()
		require.NoError(t, err)
		gotHTR, err := decoded.HashTreeRoot()
		require.NoError(t, err)
		assert.Equal(t, wantHTR, gotHTR)
	})

	t.Run("beacon block root mismatch", func(t *testing.T) {
		requested := make([]byte, 32)
		requested[0] = 1
		writer := get(requested)
		assert.Equal(t, http.StatusNotFound, writer.Code)
		assert.StringContains(t, "does not match", writer.Body.String())
	})
}

func TestProduceBlockV4_SSZ_IncludePayloadFalse(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
	v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).Return(gloasGenericBlock(), nil)

	server := &Server{
		V1Alpha1Server:        v1alpha1Server,
		SyncChecker:           &mockSync.Sync{IsSyncing: false},
		OptimisticModeFetcher: &blockchainTesting.ChainService{},
		BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
	}
	request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=false", testRandao, testGraffiti))
	request.SetPathValue("slot", "1")
	request.Header.Set("Accept", "application/octet-stream")
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	server.ProduceBlockV4(writer, request)
	assert.Equal(t, http.StatusOK, writer.Code)
	assert.Equal(t, "application/octet-stream", writer.Header().Get("Content-Type"))
}

func TestProduceBlockV4_SkipRandaoVerification(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	for _, raw := range []string{"skip_randao_verification", "skip_randao_verification=", "skip_randao_verification=true"} {
		t.Run(raw, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
			v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, req *eth.BlockRequest) (*eth.GenericBeaconBlock, error) {
					require.DeepEqual(t, common.InfiniteSignature[:], req.RandaoReveal)
					return gloasGenericBlockContents(), nil
				})
			server := &Server{
				V1Alpha1Server:        v1alpha1Server,
				SyncChecker:           &mockSync.Sync{IsSyncing: false},
				OptimisticModeFetcher: &blockchainTesting.ChainService{},
				BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
			}
			request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?graffiti=%s&include_payload=true&%s", testGraffiti, raw))
			request.SetPathValue("slot", "1")
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}
			server.ProduceBlockV4(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
		})
	}
}

func testBuilderConfig() *eth.BuilderConfig {
	return &eth.BuilderConfig{
		MinBid:             1,
		BuilderBoostFactor: 100,
		Builders: []*eth.BuilderEntry{{
			Url: []byte("http://builder.example"),
			Auth: &eth.SignedBuilderRequestAuth{
				Message:   &eth.BuilderRequestAuth{Data: []byte{0xaa}, Slot: 1},
				Signature: make([]byte, 96),
			},
			BuilderPubkeys:      [][]byte{make([]byte, 48)},
			MaxExecutionPayment: 1000,
			MinBid:              2,
			BuilderBoostFactor:  90,
		}},
	}
}

func TestProduceBlockV4_Post(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	newServer := func(t *testing.T, captured **eth.BlockRequest) *Server {
		ctrl := gomock.NewController(t)
		v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
		v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, req *eth.BlockRequest) (*eth.GenericBeaconBlock, error) {
				*captured = req
				blk := gloasGenericBlockWithBuilder(3)
				blk.PayloadValue = "2000000000000"
				blk.BuilderUrl = "http://builder.example"
				return blk, nil
			}).AnyTimes()
		return &Server{
			V1Alpha1Server:        v1alpha1Server,
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
			OptimisticModeFetcher: &blockchainTesting.ChainService{},
			BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
		}
	}
	newRequest := func(body []byte) *http.Request {
		request := httptest.NewRequest(http.MethodPost, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=true", testRandao, testGraffiti), bytes.NewReader(body))
		request.SetPathValue("slot", "1")
		request.Header.Set(api.VersionHeader, version.String(version.Gloas))
		return request
	}

	t.Run("json builder config", func(t *testing.T) {
		var captured *eth.BlockRequest
		server := newServer(t, &captured)
		body, err := json.Marshal(structs.BuilderConfigFromConsensus(testBuilderConfig()))
		require.NoError(t, err)
		request := newRequest(body)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, "http://builder.example", writer.Header().Get(api.BuilderUrlHeader))
		require.NotNil(t, captured.BuilderConfig)
		require.Equal(t, 1, len(captured.BuilderConfig.Builders))
		assert.Equal(t, "http://builder.example", string(captured.BuilderConfig.Builders[0].Url))
		assert.Equal(t, primitives.Gwei(1000), captured.BuilderConfig.Builders[0].MaxExecutionPayment)
	})

	t.Run("ssz builder config", func(t *testing.T) {
		var captured *eth.BlockRequest
		server := newServer(t, &captured)
		body, err := testBuilderConfig().MarshalSSZ()
		require.NoError(t, err)
		request := newRequest(body)
		request.Header.Set("Content-Type", api.OctetStreamMediaType)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, "http://builder.example", writer.Header().Get(api.BuilderUrlHeader))
		require.NotNil(t, captured.BuilderConfig)
		require.Equal(t, 1, len(captured.BuilderConfig.Builders))
		assert.Equal(t, "http://builder.example", string(captured.BuilderConfig.Builders[0].Url))
	})

	t.Run("missing version header", func(t *testing.T) {
		var captured *eth.BlockRequest
		server := newServer(t, &captured)
		request := newRequest([]byte("{}"))
		request.Header.Del(api.VersionHeader)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, api.VersionHeader+" header is required", writer.Body.String())
	})

	t.Run("pre-gloas version header", func(t *testing.T) {
		var captured *eth.BlockRequest
		server := newServer(t, &captured)
		request := newRequest([]byte("{}"))
		request.Header.Set(api.VersionHeader, version.String(version.Fulu))
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusBadRequest, writer.Code)
	})

	t.Run("empty body", func(t *testing.T) {
		var captured *eth.BlockRequest
		server := newServer(t, &captured)
		request := newRequest(nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "No data submitted", writer.Body.String())
	})

	t.Run("malformed json", func(t *testing.T) {
		var captured *eth.BlockRequest
		server := newServer(t, &captured)
		request := newRequest([]byte("{not-json"))
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusBadRequest, writer.Code)
	})

	t.Run("malformed ssz body", func(t *testing.T) {
		var captured *eth.BlockRequest
		server := newServer(t, &captured)
		request := newRequest([]byte{0x01, 0x02})
		request.Header.Set("Content-Type", api.OctetStreamMediaType)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "Could not decode SSZ builder config", writer.Body.String())
	})

	t.Run("no builder win leaves header unset", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
		v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).Return(gloasGenericBlock(), nil)
		server := &Server{
			V1Alpha1Server:        v1alpha1Server,
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
			OptimisticModeFetcher: &blockchainTesting.ChainService{},
			BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
		}
		body, err := json.Marshal(structs.BuilderConfigFromConsensus(testBuilderConfig()))
		require.NoError(t, err)
		request := newRequest(body)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		_, present := writer.Header()[api.BuilderUrlHeader]
		require.Equal(t, false, present)
	})

	t.Run("missing include_payload", func(t *testing.T) {
		var captured *eth.BlockRequest
		server := newServer(t, &captured)
		body, err := json.Marshal(structs.BuilderConfigFromConsensus(testBuilderConfig()))
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s", testRandao), bytes.NewReader(body))
		request.SetPathValue("slot", "1")
		request.Header.Set(api.VersionHeader, version.String(version.Gloas))
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "include_payload is required", writer.Body.String())
	})

	t.Run("invalid include_payload", func(t *testing.T) {
		var captured *eth.BlockRequest
		server := newServer(t, &captured)
		body, err := json.Marshal(structs.BuilderConfigFromConsensus(testBuilderConfig()))
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&include_payload=banana", testRandao), bytes.NewReader(body))
		request.SetPathValue("slot", "1")
		request.Header.Set(api.VersionHeader, version.String(version.Gloas))
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "invalid include_payload", writer.Body.String())
	})

	t.Run("neutral config without builders", func(t *testing.T) {
		var captured *eth.BlockRequest
		server := newServer(t, &captured)
		request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=true", testRandao, testGraffiti))
		request.SetPathValue("slot", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		require.NotNil(t, captured.BuilderConfig)
		require.Equal(t, 0, len(captured.BuilderConfig.Builders))
		require.Equal(t, uint64(100), captured.BuilderConfig.BuilderBoostFactor)
	})
}

func TestProduceBlockV4_Heze(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	hezeContents := func() *eth.GenericBeaconBlock {
		return &eth.GenericBeaconBlock{Block: &eth.GenericBeaconBlock_HezeContents{HezeContents: &eth.BeaconBlockContentsHeze{
			Block:                    util.NewBeaconBlockHeze().Block,
			ExecutionPayloadEnvelope: testEnvelope(),
		}}}
	}
	produce := func(t *testing.T, blk *eth.GenericBeaconBlock, ssz bool) *httptest.ResponseRecorder {
		ctrl := gomock.NewController(t)
		v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
		v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).Return(blk, nil)
		server := &Server{
			V1Alpha1Server:        v1alpha1Server,
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
			OptimisticModeFetcher: &blockchainTesting.ChainService{},
			BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
		}
		request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=true", testRandao, testGraffiti))
		request.SetPathValue("slot", "1")
		if ssz {
			request.Header.Set("Accept", api.OctetStreamMediaType)
		}
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, "heze", writer.Header().Get(api.VersionHeader))
		return writer
	}

	t.Run("contents json", func(t *testing.T) {
		writer := produce(t, hezeContents(), false)
		require.Equal(t, "true", writer.Header().Get(api.ExecutionPayloadIncludedHeader))
		var resp structs.ProduceBlockV4Response
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
		require.Equal(t, "heze", resp.Version)
		require.Equal(t, true, resp.ExecutionPayloadIncluded)
		var contents structs.BlockContentsHeze
		require.NoError(t, json.Unmarshal(resp.Data, &contents))
		require.NotNil(t, contents.Block)
		require.NotNil(t, contents.ExecutionPayloadEnvelope)
	})
	t.Run("contents ssz", func(t *testing.T) {
		blk := hezeContents()
		writer := produce(t, blk, true)
		require.Equal(t, "true", writer.Header().Get(api.ExecutionPayloadIncludedHeader))
		want, err := blk.GetHezeContents().MarshalSSZ()
		require.NoError(t, err)
		require.DeepEqual(t, want, writer.Body.Bytes())
	})
	t.Run("builder bid block carries the builder url", func(t *testing.T) {
		blk := &eth.GenericBeaconBlock{
			Block:      &eth.GenericBeaconBlock_Heze{Heze: util.NewBeaconBlockHeze().Block},
			BuilderUrl: "http://builder.example",
		}
		writer := produce(t, blk, false)
		require.Equal(t, "false", writer.Header().Get(api.ExecutionPayloadIncludedHeader))
		require.Equal(t, "http://builder.example", writer.Header().Get(api.BuilderUrlHeader))
		var resp structs.ProduceBlockV4Response
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
		require.Equal(t, false, resp.ExecutionPayloadIncluded)
		var block structs.BeaconBlockHeze
		require.NoError(t, json.Unmarshal(resp.Data, &block))
	})

	hezeBlock := util.NewBeaconBlockHeze().Block
	hezeBlock.Body.SignedExecutionPayloadBid.Message.InclusionListBits = []byte{0x05, 0x00}
	for _, ssz := range []bool{false, true} {
		t.Run(fmt.Sprintf("ssz=%v", ssz), func(t *testing.T) {
			ctrl := gomock.NewController(t)
			v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(ctrl)
			v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).Return(&eth.GenericBeaconBlock{Block: &eth.GenericBeaconBlock_Heze{Heze: hezeBlock}}, nil)
			server := &Server{
				V1Alpha1Server:        v1alpha1Server,
				SyncChecker:           &mockSync.Sync{IsSyncing: false},
				OptimisticModeFetcher: &blockchainTesting.ChainService{},
				BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
			}
			// A bare block response carries no execution payload.
			request := produceV4Request(t, fmt.Sprintf("http://foo.example/eth/v4/validator/blocks/1?randao_reveal=%s&graffiti=%s&include_payload=true", testRandao, testGraffiti))
			request.SetPathValue("slot", "1")
			if ssz {
				request.Header.Set("Accept", "application/octet-stream")
			}
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}
			server.ProduceBlockV4(writer, request)
			require.Equal(t, http.StatusOK, writer.Code)
			require.Equal(t, "heze", writer.Header().Get(api.VersionHeader))
			require.Equal(t, "false", writer.Header().Get(api.ExecutionPayloadIncludedHeader))

			got := &eth.BeaconBlockHeze{}
			if ssz {
				require.NoError(t, got.UnmarshalSSZ(writer.Body.Bytes()))
			} else {
				var resp structs.ProduceBlockV4Response
				require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
				require.Equal(t, "heze", resp.Version)
				require.Equal(t, false, resp.ExecutionPayloadIncluded)
				var block structs.BeaconBlockHeze
				require.NoError(t, json.Unmarshal(resp.Data, &block))
				var err error
				got, err = block.ToConsensus()
				require.NoError(t, err)
			}
			require.DeepEqual(t, hezeBlock, got)
		})
	}
}
