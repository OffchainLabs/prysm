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
	rewardtesting "github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/rewards/testing"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	mock2 "github.com/OffchainLabs/prysm/v7/testing/mock"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/mock/gomock"
)

func izarForkAtGenesis(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 0
	cfg.IzarForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
}

func testEnvelopeIzar() *eth.ExecutionPayloadEnvelopeIzar {
	gloas := testEnvelope()
	return &eth.ExecutionPayloadEnvelopeIzar{
		Payload: gloas.Payload,
		ExecutionRequests: &enginev1.ExecutionRequestsIzar{
			ValidatorDeposits: []*enginev1.ValidatorDepositRequest{{
				Pubkey:              bytes.Repeat([]byte{1}, fieldparams.XMSSPubkeyLength),
				VrfRoot:             bytes.Repeat([]byte{2}, fieldparams.VRFNodeLength),
				ExecutionAddress:    bytes.Repeat([]byte{3}, 20),
				MaxEffectiveBalance: 32_000_000_000,
				Amount:              32_000_000_000,
			}},
		},
		BuilderIndex:          gloas.BuilderIndex,
		BeaconBlockRoot:       gloas.BeaconBlockRoot,
		ParentBeaconBlockRoot: gloas.ParentBeaconBlockRoot,
	}
}

func TestProduceBlockV4_Izar(t *testing.T) {
	izarForkAtGenesis(t)

	vrfProof := make([]byte, fieldparams.VRFProofNodes*fieldparams.VRFNodeLength)
	for i := range vrfProof {
		vrfProof[i] = byte(i)
	}
	block := func() *eth.BeaconBlockIzar {
		return util.HydrateSignedBeaconBlockIzar(&eth.SignedBeaconBlockIzar{}).Block
	}
	izarContents := func() *eth.GenericBeaconBlock {
		return &eth.GenericBeaconBlock{Block: &eth.GenericBeaconBlock_IzarContents{IzarContents: &eth.BeaconBlockContentsIzar{
			Block:                    block(),
			ExecutionPayloadEnvelope: testEnvelopeIzar(),
		}}}
	}
	produce := func(t *testing.T, blk *eth.GenericBeaconBlock, query string, ssz bool, captured **eth.BlockRequest) *httptest.ResponseRecorder {
		v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(gomock.NewController(t))
		v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, req *eth.BlockRequest) (*eth.GenericBeaconBlock, error) {
				if captured != nil {
					*captured = req
				}
				return blk, nil
			}).AnyTimes()
		server := &Server{
			V1Alpha1Server:        v1alpha1Server,
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
			OptimisticModeFetcher: &blockchainTesting.ChainService{},
			BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
		}
		request := produceV4Request(t, "http://foo.example/eth/v4/validator/blocks/1?"+query)
		request.SetPathValue("slot", "1")
		if ssz {
			request.Header.Set("Accept", api.OctetStreamMediaType)
		}
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		return writer
	}
	proofQuery := fmt.Sprintf("randao_reveal=%s&graffiti=%s&include_payload=true", hexutil.Encode(vrfProof), testGraffiti)

	t.Run("contents json", func(t *testing.T) {
		var captured *eth.BlockRequest
		writer := produce(t, izarContents(), proofQuery, false, &captured)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, "izar", writer.Header().Get(api.VersionHeader))
		require.Equal(t, "true", writer.Header().Get(api.ExecutionPayloadIncludedHeader))
		require.DeepEqual(t, vrfProof, captured.RandaoReveal)
		var resp structs.ProduceBlockV4Response
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
		require.Equal(t, "izar", resp.Version)
		require.Equal(t, true, resp.ExecutionPayloadIncluded)
		var contents structs.BlockContentsIzar
		require.NoError(t, json.Unmarshal(resp.Data, &contents))
		gotBlock, gotEnvelope, _, _, err := contents.ToConsensus()
		require.NoError(t, err)
		wantRoot, err := block().HashTreeRoot()
		require.NoError(t, err)
		gotRoot, err := gotBlock.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantRoot, gotRoot)
		wantRoot, err = testEnvelopeIzar().HashTreeRoot()
		require.NoError(t, err)
		gotRoot, err = gotEnvelope.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantRoot, gotRoot)
	})
	t.Run("contents ssz", func(t *testing.T) {
		blk := izarContents()
		writer := produce(t, blk, proofQuery, true, nil)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, "izar", writer.Header().Get(api.VersionHeader))
		want, err := blk.GetIzarContents().MarshalSSZ()
		require.NoError(t, err)
		require.DeepEqual(t, want, writer.Body.Bytes())
	})
	t.Run("block alone", func(t *testing.T) {
		blk := &eth.GenericBeaconBlock{Block: &eth.GenericBeaconBlock_Izar{Izar: block()}}
		writer := produce(t, blk, proofQuery, false, nil)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, "izar", writer.Header().Get(api.VersionHeader))
		require.Equal(t, "false", writer.Header().Get(api.ExecutionPayloadIncludedHeader))
		var resp structs.ProduceBlockV4Response
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
		var got structs.BeaconBlockIzar
		require.NoError(t, json.Unmarshal(resp.Data, &got))
		consensus, err := got.ToConsensus()
		require.NoError(t, err)
		wantRoot, err := block().HashTreeRoot()
		require.NoError(t, err)
		gotRoot, err := consensus.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantRoot, gotRoot)
	})
	t.Run("a BLS signature is not a randao reveal", func(t *testing.T) {
		query := fmt.Sprintf("randao_reveal=%s&include_payload=true", testRandao)
		writer := produce(t, izarContents(), query, false, nil)
		require.Equal(t, http.StatusBadRequest, writer.Code)
		require.StringContains(t, "unable to decode randao reveal", writer.Body.String())
	})
	t.Run("skipped randao verification sends an empty proof", func(t *testing.T) {
		var captured *eth.BlockRequest
		writer := produce(t, izarContents(), "skip_randao_verification&include_payload=true", false, &captured)
		require.Equal(t, http.StatusOK, writer.Code)
		require.DeepEqual(t, make([]byte, len(vrfProof)), captured.RandaoReveal)
	})
}

func TestExecutionPayloadEnvelope_Izar(t *testing.T) {
	izarForkAtGenesis(t)

	envelope := testEnvelopeIzar()
	wantHTR, err := envelope.HashTreeRoot()
	require.NoError(t, err)
	bbrHex := hexutil.Encode(envelope.BeaconBlockRoot)

	get := func(t *testing.T, accept string) *httptest.ResponseRecorder {
		v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(gomock.NewController(t))
		v1alpha1Server.EXPECT().GetExecutionPayloadEnvelopeV2(gomock.Any(), gomock.Any()).Return(
			&eth.ExecutionPayloadEnvelopeResponse{Envelope: &eth.ExecutionPayloadEnvelopeResponse_Izar{Izar: envelope}}, nil,
		)
		server := &Server{V1Alpha1Server: v1alpha1Server}
		request := httptest.NewRequest(http.MethodGet, "http://foo.example/eth/v1/validator/execution_payload_envelope/1/"+bbrHex, nil)
		request.SetPathValue("slot", "1")
		request.SetPathValue("beacon_block_root", bbrHex)
		request.Header.Set("Accept", accept)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ExecutionPayloadEnvelope(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, version.String(version.Izar), writer.Header().Get(api.VersionHeader))
		return writer
	}

	t.Run("ssz", func(t *testing.T) {
		decoded := &eth.ExecutionPayloadEnvelopeIzar{}
		require.NoError(t, decoded.UnmarshalSSZ(get(t, api.OctetStreamMediaType).Body.Bytes()))
		gotHTR, err := decoded.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantHTR, gotHTR)
	})
	t.Run("json", func(t *testing.T) {
		resp := &struct {
			Version string                                `json:"version"`
			Data    *structs.ExecutionPayloadEnvelopeIzar `json:"data"`
		}{}
		require.NoError(t, json.Unmarshal(get(t, api.JsonMediaType).Body.Bytes(), resp))
		require.Equal(t, version.String(version.Izar), resp.Version)
		decoded, err := resp.Data.ToConsensus()
		require.NoError(t, err)
		gotHTR, err := decoded.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantHTR, gotHTR)
	})
}
