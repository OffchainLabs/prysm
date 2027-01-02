package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	mock2 "github.com/OffchainLabs/prysm/v7/testing/mock"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/emptypb"
)

func izarForkAtGenesis(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 0
	cfg.IzarForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
}

func testSignedBlockIzar() *eth.SignedBeaconBlockIzar {
	blk := util.HydrateSignedBeaconBlockIzar(&eth.SignedBeaconBlockIzar{})
	blk.Block.Slot = 9
	blk.Block.ProposerIndex = 4
	blk.Signature = bytes.Repeat([]byte{0x5a}, fieldparams.XMSSSignatureLength)
	return blk
}

func TestPublishBlockV2_Izar(t *testing.T) {
	izarForkAtGenesis(t)

	blk := testSignedBlockIzar()
	wantRoot, err := blk.HashTreeRoot()
	require.NoError(t, err)
	jsonBody, err := json.Marshal(structs.SignedBeaconBlockIzarFromConsensus(blk))
	require.NoError(t, err)
	sszBody, err := blk.MarshalSSZ()
	require.NoError(t, err)

	tests := []struct {
		name string
		body []byte
		ssz  bool
	}{
		{"json", jsonBody, false},
		{"ssz", sszBody, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(gomock.NewController(t))
			v1alpha1Server.EXPECT().ProposeBeaconBlock(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, req *eth.GenericSignedBeaconBlock) (*eth.ProposeResponse, error) {
					gotRoot, err := req.GetIzar().HashTreeRoot()
					require.NoError(t, err)
					require.Equal(t, wantRoot, gotRoot)
					return &eth.ProposeResponse{}, nil
				})
			server := &Server{
				V1Alpha1ValidatorServer: v1alpha1Server,
				SyncChecker:             &mockSync.Sync{IsSyncing: false},
			}
			request := httptest.NewRequest(http.MethodPost, "http://foo.example", bytes.NewReader(tt.body))
			if tt.ssz {
				request.Header.Set("Content-Type", api.OctetStreamMediaType)
			}
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}
			request.Header.Set(api.VersionHeader, version.String(version.Izar))
			server.PublishBlockV2(writer, request)
			require.Equal(t, http.StatusOK, writer.Code)
		})
	}

	t.Run("an izar body under the heze version is rejected", func(t *testing.T) {
		for _, ssz := range []bool{false, true} {
			server := &Server{SyncChecker: &mockSync.Sync{IsSyncing: false}}
			body := jsonBody
			if ssz {
				body = sszBody
			}
			request := httptest.NewRequest(http.MethodPost, "http://foo.example", bytes.NewReader(body))
			if ssz {
				request.Header.Set("Content-Type", api.OctetStreamMediaType)
			}
			request.Header.Set(api.VersionHeader, version.String(version.Heze))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}
			server.PublishBlockV2(writer, request)
			require.Equal(t, http.StatusBadRequest, writer.Code)
		}
	})
}

func TestVersionHeaderFromRequest_Izar(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 6
	cfg.HezeForkEpoch = 7
	cfg.IzarForkEpoch = 8
	params.OverrideBeaconConfig(cfg)

	slotsPerEpoch := uint64(cfg.SlotsPerEpoch)
	got, err := versionHeaderFromRequest([]byte(fmt.Sprintf(`{"message":{"slot":"%d"}}`, 8*slotsPerEpoch)))
	require.NoError(t, err)
	require.Equal(t, version.String(version.Izar), got)
	got, err = versionHeaderFromRequest([]byte(fmt.Sprintf(`{"message":{"slot":"%d"}}`, 8*slotsPerEpoch-1)))
	require.NoError(t, err)
	require.Equal(t, version.String(version.Heze), got)
}

func TestPublishExecutionPayloadEnvelope_Izar(t *testing.T) {
	izarForkAtGenesis(t)

	gloas := testSignedEnvelope()
	signed := &eth.SignedExecutionPayloadEnvelopeIzar{
		Message: &eth.ExecutionPayloadEnvelopeIzar{
			Payload: gloas.Message.Payload,
			ExecutionRequests: &enginev1.ExecutionRequestsIzar{
				ValidatorDeposits: []*enginev1.ValidatorDepositRequest{{
					Pubkey:              bytes.Repeat([]byte{1}, fieldparams.XMSSPubkeyLength),
					VrfRoot:             bytes.Repeat([]byte{2}, fieldparams.VRFNodeLength),
					ExecutionAddress:    bytes.Repeat([]byte{3}, 20),
					MaxEffectiveBalance: 32_000_000_000,
					Amount:              32_000_000_000,
				}},
			},
			BuilderIndex:          gloas.Message.BuilderIndex,
			BeaconBlockRoot:       gloas.Message.BeaconBlockRoot,
			ParentBeaconBlockRoot: gloas.Message.ParentBeaconBlockRoot,
		},
		Signature: bytes.Repeat([]byte{0x5a}, fieldparams.XMSSSignatureLength),
	}
	wantRoot, err := signed.HashTreeRoot()
	require.NoError(t, err)
	sszBody, err := signed.MarshalSSZ()
	require.NoError(t, err)
	jsonBody, err := structs.SignedExecutionPayloadEnvelopeJSON(signed)
	require.NoError(t, err)
	blobs := [][]byte{bytes.Repeat([]byte{7}, fieldparams.BlobSize)}
	proofs := [][]byte{bytes.Repeat([]byte{8}, 48)}
	contents := &eth.SignedExecutionPayloadEnvelopeContentsIzar{SignedExecutionPayloadEnvelope: signed, KzgProofs: proofs, Blobs: blobs}
	contentsSSZ, err := contents.MarshalSSZ()
	require.NoError(t, err)
	contentsStruct, err := structs.SignedExecutionPayloadEnvelopeContentsIzarFromConsensus(signed, proofs, blobs)
	require.NoError(t, err)
	contentsJSON, err := json.Marshal(contentsStruct)
	require.NoError(t, err)

	tests := []struct {
		name         string
		body         []byte
		ssz          bool
		blobIncluded bool
	}{
		{"json", jsonBody, false, false},
		{"json contents", contentsJSON, false, true},
		{"ssz", sszBody, true, false},
		{"ssz contents", contentsSSZ, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(gomock.NewController(t))
			v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, in *eth.GenericSignedExecutionPayloadEnvelope) (*emptypb.Empty, error) {
					got := in.GetSignedEnvelopeIzar()
					if tt.blobIncluded {
						got = in.GetContentsIzar().GetSignedExecutionPayloadEnvelope()
						require.DeepEqual(t, blobs, in.GetContentsIzar().GetBlobs())
						require.DeepEqual(t, proofs, in.GetContentsIzar().GetKzgProofs())
					}
					gotRoot, err := got.HashTreeRoot()
					require.NoError(t, err)
					require.Equal(t, wantRoot, gotRoot)
					return &emptypb.Empty{}, nil
				})
			s := &Server{V1Alpha1ValidatorServer: v1alpha1Server}
			wireEnvelopeGossipDeps(t, s)
			req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(tt.body))
			if tt.ssz {
				req.Header.Set("Content-Type", api.OctetStreamMediaType)
			}
			req.Header.Set(api.VersionHeader, version.String(version.Izar))
			req.Header.Set(api.BlobDataIncludedHeader, strconv.FormatBool(tt.blobIncluded))
			w := httptest.NewRecorder()
			w.Body = &bytes.Buffer{}
			s.PublishExecutionPayloadEnvelope(w, req)
			require.Equal(t, http.StatusOK, w.Code)
		})
	}

	t.Run("an izar body under the heze version is rejected", func(t *testing.T) {
		s := &Server{}
		wireEnvelopeGossipDeps(t, s)
		req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(sszBody))
		req.Header.Set("Content-Type", api.OctetStreamMediaType)
		req.Header.Set(api.VersionHeader, version.String(version.Heze))
		req.Header.Set(api.BlobDataIncludedHeader, "false")
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		s.PublishExecutionPayloadEnvelope(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
	})
}
