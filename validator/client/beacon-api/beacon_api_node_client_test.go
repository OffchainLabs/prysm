package beacon_api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api/fallback"
	"github.com/OffchainLabs/prysm/v7/api/rest"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/client/beacon-api/mock"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestGetGenesis(t *testing.T) {
	testCases := []struct {
		name                    string
		genesisResponse         *structs.Genesis
		genesisError            error
		depositContractResponse structs.GetDepositContractResponse
		depositContractError    error
		queriesDepositContract  bool
		expectedResponse        *ethpb.Genesis
		expectedError           string
	}{
		{
			name:          "fails to get genesis",
			genesisError:  errors.New("foo error"),
			expectedError: "failed to get genesis: foo error",
		},
		{
			name: "fails to decode genesis validator root",
			genesisResponse: &structs.Genesis{
				GenesisTime:           "1",
				GenesisValidatorsRoot: "foo",
			},
			expectedError: "failed to decode genesis validator root `foo`",
		},
		{
			name: "fails to parse genesis time",
			genesisResponse: &structs.Genesis{
				GenesisTime:           "foo",
				GenesisValidatorsRoot: hexutil.Encode([]byte{1}),
			},
			expectedError: "failed to parse genesis time `foo`",
		},
		{
			name: "fails to query contract information",
			genesisResponse: &structs.Genesis{
				GenesisTime:           "1",
				GenesisValidatorsRoot: hexutil.Encode([]byte{2}),
			},
			depositContractError:   errors.New("foo error"),
			queriesDepositContract: true,
			expectedError:          "foo error",
		},
		{
			name: "fails to read nil deposit contract data",
			genesisResponse: &structs.Genesis{
				GenesisTime:           "1",
				GenesisValidatorsRoot: hexutil.Encode([]byte{2}),
			},
			queriesDepositContract: true,
			depositContractResponse: structs.GetDepositContractResponse{
				Data: nil,
			},
			expectedError: "deposit contract data is nil",
		},
		{
			name: "fails to decode deposit contract address",
			genesisResponse: &structs.Genesis{
				GenesisTime:           "1",
				GenesisValidatorsRoot: hexutil.Encode([]byte{2}),
			},
			queriesDepositContract: true,
			depositContractResponse: structs.GetDepositContractResponse{
				Data: &structs.DepositContractData{
					Address: "foo",
				},
			},
			expectedError: "failed to decode deposit contract address `foo`",
		},
		{
			name: "successfully retrieves genesis info",
			genesisResponse: &structs.Genesis{
				GenesisTime:           "654812",
				GenesisValidatorsRoot: hexutil.Encode([]byte{2}),
			},
			queriesDepositContract: true,
			depositContractResponse: structs.GetDepositContractResponse{
				Data: &structs.DepositContractData{
					Address: hexutil.Encode([]byte{3}),
				},
			},
			expectedResponse: &ethpb.Genesis{
				GenesisTime: &timestamppb.Timestamp{
					Seconds: 654812,
				},
				DepositContractAddress: []byte{3},
				GenesisValidatorsRoot:  []byte{2},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			ctx := t.Context()

			genesisProvider := mock.NewMockGenesisProvider(ctrl)
			genesisProvider.EXPECT().Genesis(
				gomock.Any(),
			).Return(
				testCase.genesisResponse,
				testCase.genesisError,
			)

			depositContractJson := structs.GetDepositContractResponse{}
			handler := mock.NewMockHandler(ctrl)

			if testCase.queriesDepositContract {
				handler.EXPECT().Get(
					gomock.Any(),
					"/eth/v1/config/deposit_contract",
					&depositContractJson,
				).Return(
					testCase.depositContractError,
				).SetArg(
					2,
					testCase.depositContractResponse,
				)
			}

			nodeClient := &beaconApiNodeClient{
				genesisProvider: genesisProvider,
				handler:         handler,
			}
			response, err := nodeClient.Genesis(ctx, &emptypb.Empty{})

			if testCase.expectedResponse == nil {
				assert.ErrorContains(t, testCase.expectedError, err)
			} else {
				assert.DeepEqual(t, testCase.expectedResponse, response)
			}
		})
	}
}

func TestGetSyncStatus(t *testing.T) {
	const syncingEndpoint = "/eth/v1/node/syncing"

	testCases := []struct {
		name                 string
		restEndpointResponse structs.SyncStatusResponse
		restEndpointError    error
		expectedResponse     *ethpb.SyncStatus
		expectedError        string
	}{
		{
			name:              "fails to query REST endpoint",
			restEndpointError: errors.New("foo error"),
			expectedError:     "foo error",
		},
		{
			name:                 "returns nil syncing data",
			restEndpointResponse: structs.SyncStatusResponse{Data: nil},
			expectedError:        "syncing data is nil",
		},
		{
			name: "returns false syncing status",
			restEndpointResponse: structs.SyncStatusResponse{
				Data: &structs.SyncStatusResponseData{
					IsSyncing: false,
				},
			},
			expectedResponse: &ethpb.SyncStatus{
				Syncing: false,
			},
		},
		{
			name: "returns true syncing status",
			restEndpointResponse: structs.SyncStatusResponse{
				Data: &structs.SyncStatusResponseData{
					IsSyncing: true,
				},
			},
			expectedResponse: &ethpb.SyncStatus{
				Syncing: true,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			ctx := t.Context()

			syncingResponse := structs.SyncStatusResponse{}
			handler := mock.NewMockHandler(ctrl)
			handler.EXPECT().Get(
				gomock.Any(),
				syncingEndpoint,
				&syncingResponse,
				gomock.Any(),
				gomock.Any(),
			).Return(
				testCase.restEndpointError,
			).SetArg(
				2,
				testCase.restEndpointResponse,
			)

			nodeClient := &beaconApiNodeClient{handler: handler}
			syncStatus, err := nodeClient.SyncStatus(ctx, &emptypb.Empty{})

			if testCase.expectedResponse == nil {
				assert.ErrorContains(t, testCase.expectedError, err)
			} else {
				assert.DeepEqual(t, testCase.expectedResponse, syncStatus)
			}
		})
	}

	t.Run("multi host: first node syncing, second synced", func(t *testing.T) {
		statusPerHost := []structs.SyncStatusResponseData{{IsSyncing: true}, {IsSyncing: false}}
		nodeClient := &beaconApiNodeClient{handler: newSyncStatusNodesHandler(t, statusPerHost)}

		syncStatus, err := nodeClient.SyncStatus(t.Context(), &emptypb.Empty{})
		require.NoError(t, err)
		assert.Equal(t, false, syncStatus.Syncing)
	})
}

func TestGetVersion(t *testing.T) {
	const versionEndpoint = "/eth/v1/node/version"

	testCases := []struct {
		name                 string
		restEndpointResponse structs.GetVersionResponse
		restEndpointError    error
		expectedResponse     *ethpb.Version
		expectedError        string
	}{
		{
			name:              "fails to query REST endpoint",
			restEndpointError: errors.New("foo error"),
			expectedError:     "foo error",
		},
		{
			name:                 "returns nil version data",
			restEndpointResponse: structs.GetVersionResponse{Data: nil},
			expectedError:        "empty version response",
		},
		{
			name: "returns proper version response",
			restEndpointResponse: structs.GetVersionResponse{
				Data: &structs.Version{
					Version: "prysm/local",
				},
			},
			expectedResponse: &ethpb.Version{
				Version: "prysm/local",
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			ctx := t.Context()

			var versionResponse structs.GetVersionResponse
			handler := mock.NewMockHandler(ctrl)
			handler.EXPECT().Get(
				gomock.Any(),
				versionEndpoint,
				&versionResponse,
			).Return(
				testCase.restEndpointError,
			).SetArg(
				2,
				testCase.restEndpointResponse,
			)

			nodeClient := &beaconApiNodeClient{handler: handler}
			version, err := nodeClient.Version(ctx, &emptypb.Empty{})

			if testCase.expectedResponse == nil {
				assert.ErrorContains(t, testCase.expectedError, err)
			} else {
				assert.DeepEqual(t, testCase.expectedResponse, version)
			}
		})
	}
}

func TestReadyStatus(t *testing.T) {
	const (
		healthEndpoint  = "/eth/v1/node/health"
		syncingEndpoint = "/eth/v1/node/syncing"
	)

	testCases := []struct {
		name           string
		statusCode     int
		err            error
		syncing        *structs.SyncStatusResponseData // nil means /eth/v1/node/syncing is not queried
		syncingErr     error
		expectedStatus fallback.NodeStatus
	}{
		{
			name:           "ready for 200 OK",
			statusCode:     http.StatusOK,
			expectedStatus: fallback.NodeReady,
		},
		{
			name:           "syncing for 206 Partial Content while syncing",
			statusCode:     http.StatusPartialContent,
			syncing:        &structs.SyncStatusResponseData{IsSyncing: true, IsOptimistic: true},
			expectedStatus: fallback.NodeSyncing,
		},
		{
			name:           "optimistic for 206 Partial Content while synced but optimistic",
			statusCode:     http.StatusPartialContent,
			syncing:        &structs.SyncStatusResponseData{IsSyncing: false, IsOptimistic: true},
			expectedStatus: fallback.NodeOptimistic,
		},
		{
			name:           "not ready for 206 Partial Content when sync status fails",
			statusCode:     http.StatusPartialContent,
			syncing:        &structs.SyncStatusResponseData{},
			syncingErr:     errors.New("request failed"),
			expectedStatus: fallback.NodeNotReady,
		},
		{
			name:           "not ready for 206 Partial Content when neither syncing nor optimistic",
			statusCode:     http.StatusPartialContent,
			syncing:        &structs.SyncStatusResponseData{},
			expectedStatus: fallback.NodeNotReady,
		},
		{
			name:           "unavailable for 503 Service Unavailable",
			statusCode:     http.StatusServiceUnavailable,
			expectedStatus: fallback.NodeUnavailable,
		},
		{
			name:           "unavailable for 500 Internal Server Error",
			statusCode:     http.StatusInternalServerError,
			expectedStatus: fallback.NodeUnavailable,
		},
		{
			name:           "unavailable on error",
			err:            errors.New("request failed"),
			expectedStatus: fallback.NodeUnavailable,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			ctx := t.Context()

			handler := mock.NewMockHandler(ctrl)
			handler.EXPECT().GetStatusCode(
				gomock.Any(),
				healthEndpoint,
			).Return(tc.statusCode, tc.err)
			handler.EXPECT().Host().Return("http://localhost:3500").AnyTimes()
			if tc.syncing != nil {
				handler.EXPECT().Get(
					gomock.Any(),
					syncingEndpoint,
					&structs.SyncStatusResponse{},
				).SetArg(
					2,
					structs.SyncStatusResponse{Data: tc.syncing},
				).Return(tc.syncingErr)
			}

			nodeClient := &beaconApiNodeClient{handler: handler}
			assert.Equal(t, tc.expectedStatus, nodeClient.ReadyStatus(ctx))
		})
	}

	// Real multi-host handler.
	t.Run("multi host: one node ready", func(t *testing.T) {
		nodeClient := newHealthNodeClient(t, healthNode(t, http.StatusPartialContent, &structs.SyncStatusResponseData{IsSyncing: true}), healthNode(t, http.StatusOK, nil))
		assert.Equal(t, fallback.NodeReady, nodeClient.ReadyStatus(t.Context()))
	})

	t.Run("multi host: no node ready reports the first node", func(t *testing.T) {
		nodeClient := newHealthNodeClient(t, healthNode(t, http.StatusServiceUnavailable, nil), healthNode(t, http.StatusPartialContent, &structs.SyncStatusResponseData{IsSyncing: true}))
		assert.Equal(t, fallback.NodeUnavailable, nodeClient.ReadyStatus(t.Context()))
	})
}

func TestHealthStatuses(t *testing.T) {
	t.Run("one ready node ends the check", func(t *testing.T) {
		ready := healthNode(t, http.StatusOK, nil)
		nodeClient := newHealthNodeClient(t, healthNode(t, http.StatusServiceUnavailable, nil), ready)

		statuses := nodeClient.healthStatuses(t.Context())
		require.Equal(t, 1, len(statuses))
		assert.DeepEqual(t, fallback.HostStatus{Host: ready, Status: fallback.NodeReady}, statuses[0])
	})

	t.Run("each node reports its own status", func(t *testing.T) {
		syncing := healthNode(t, http.StatusPartialContent, &structs.SyncStatusResponseData{IsSyncing: true})
		optimistic := healthNode(t, http.StatusPartialContent, &structs.SyncStatusResponseData{IsOptimistic: true})
		unavailable := healthNode(t, http.StatusServiceUnavailable, nil)
		nodeClient := newHealthNodeClient(t, syncing, optimistic, unavailable)

		expected := []fallback.HostStatus{
			{Host: syncing, Status: fallback.NodeSyncing},
			{Host: optimistic, Status: fallback.NodeOptimistic},
			{Host: unavailable, Status: fallback.NodeUnavailable},
		}
		assert.DeepEqual(t, expected, nodeClient.healthStatuses(t.Context()))
	})
}

// healthNode starts a beacon node answering /eth/v1/node/health with statusCode
// and /eth/v1/node/syncing with syncing, and returns its URL.
func healthNode(t *testing.T, statusCode int, syncing *structs.SyncStatusResponseData) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eth/v1/node/health":
			w.WriteHeader(statusCode)
		case "/eth/v1/node/syncing":
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(structs.SyncStatusResponse{Data: syncing}); err != nil {
				t.Errorf("encode: %v", err)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	return server.URL
}

// newHealthNodeClient returns a node client querying every given beacon node.
func newHealthNodeClient(t *testing.T, hosts ...string) *beaconApiNodeClient {
	provider, err := rest.NewRestConnectionProvider(strings.Join(hosts, ","))
	require.NoError(t, err)

	return &beaconApiNodeClient{handler: provider.Handler()}
}
