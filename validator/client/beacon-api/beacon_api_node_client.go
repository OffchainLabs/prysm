package beacon_api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/fallback"
	"github.com/OffchainLabs/prysm/v7/api/rest"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/golang/protobuf/ptypes/empty"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	_ = iface.NodeClient(&beaconApiNodeClient{})
)

type beaconApiNodeClient struct {
	fallbackClient  iface.NodeClient
	handler         rest.Handler
	genesisProvider GenesisProvider
}

// SyncStatus reports the node as synced if any configured beacon node is synced.
// It queries every node concurrently and prefers a synced one.
func (c *beaconApiNodeClient) SyncStatus(ctx context.Context, _ *empty.Empty) (*ethpb.SyncStatus, error) {
	syncingResponse := structs.SyncStatusResponse{}
	if err := c.handler.Get(ctx, "/eth/v1/node/syncing", &syncingResponse, rest.WithRace(), rest.WithAccept(isSyncedResponse)); err != nil {
		return nil, err
	}

	if syncingResponse.Data == nil {
		return nil, errors.New("syncing data is nil")
	}

	return &ethpb.SyncStatus{
		Syncing: syncingResponse.Data.IsSyncing,
	}, nil
}

func (c *beaconApiNodeClient) Genesis(ctx context.Context, _ *empty.Empty) (*ethpb.Genesis, error) {
	genesisJson, err := c.genesisProvider.Genesis(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get genesis")
	}

	genesisValidatorRoot, err := hexutil.Decode(genesisJson.GenesisValidatorsRoot)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to decode genesis validator root `%s`", genesisJson.GenesisValidatorsRoot)
	}

	genesisTime, err := strconv.ParseInt(genesisJson.GenesisTime, 10, 64)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to parse genesis time `%s`", genesisJson.GenesisTime)
	}

	depositContractJson := structs.GetDepositContractResponse{}
	if err = c.handler.Get(ctx, "/eth/v1/config/deposit_contract", &depositContractJson); err != nil {
		return nil, err
	}

	if depositContractJson.Data == nil {
		return nil, errors.New("deposit contract data is nil")
	}

	depositContactAddress, err := hexutil.Decode(depositContractJson.Data.Address)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to decode deposit contract address `%s`", depositContractJson.Data.Address)
	}

	return &ethpb.Genesis{
		GenesisTime: &timestamppb.Timestamp{
			Seconds: genesisTime,
		},
		DepositContractAddress: depositContactAddress,
		GenesisValidatorsRoot:  genesisValidatorRoot,
	}, nil
}

func (c *beaconApiNodeClient) Version(ctx context.Context, _ *empty.Empty) (*ethpb.Version, error) {
	var versionResponse structs.GetVersionResponse
	if err := c.handler.Get(ctx, "/eth/v1/node/version", &versionResponse); err != nil {
		return nil, err
	}

	if versionResponse.Data == nil || versionResponse.Data.Version == "" {
		return nil, errors.New("empty version response")
	}

	return &ethpb.Version{
		Version: versionResponse.Data.Version,
	}, nil
}

func (c *beaconApiNodeClient) Peers(ctx context.Context, in *empty.Empty) (*ethpb.Peers, error) {
	if c.fallbackClient != nil {
		return c.fallbackClient.Peers(ctx, in)
	}

	// TODO: Implement me
	return nil, errors.New("beaconApiNodeClient.Peers is not implemented. To use a fallback client, pass a fallback client as the last argument of NewBeaconApiNodeClientWithFallback.")
}

// ReadyStatus reports whether a beacon node can serve validator duties.
// It returns NodeReady if any configured endpoint is ready, else the status of the first endpoint.
func (c *beaconApiNodeClient) ReadyStatus(ctx context.Context) fallback.NodeStatus {
	statuses := c.healthStatuses(ctx)
	if len(statuses) == 0 {
		return fallback.NodeUnavailable
	}

	return statuses[0].Status
}

// healthStatuses checks every configured endpoint concurrently.
// A ready endpoint ends the check early and is returned alone.
// Otherwise, every endpoint's status is returned in configuration order.
func (c *beaconApiNodeClient) healthStatuses(ctx context.Context) []fallback.HostStatus {
	handlers := rest.EndpointHandlers(c.handler)
	if len(handlers) == 1 {
		return []fallback.HostStatus{{Host: handlers[0].Host(), Status: endpointStatus(ctx, handlers[0])}}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	statuses := make([]fallback.HostStatus, len(handlers))
	done := make(chan int, len(handlers))
	for i, h := range handlers {
		go func() {
			statuses[i] = fallback.HostStatus{Host: h.Host(), Status: endpointStatus(ctx, h)}
			done <- i
		}()
	}

	for range handlers {
		select {
		case i := <-done:
			if statuses[i].Status == fallback.NodeReady {
				return []fallback.HostStatus{statuses[i]}
			}
		case <-ctx.Done():
			return nil
		}
	}

	return statuses
}

// endpointStatus reports whether the beacon node behind a single endpoint can serve validator duties.
// Only 200 OK means the node is synced and not optimistic. 206 Partial Content
// means syncing or optimistic, which /eth/v1/node/syncing tells apart.
func endpointStatus(ctx context.Context, h rest.Handler) fallback.NodeStatus {
	statusCode, err := h.GetStatusCode(ctx, "/eth/v1/node/health")
	if err != nil {
		log.WithError(err).WithField("url", api.RedactEndpoint(h.Host())).Debug("Failed to get health of node")
		return fallback.NodeUnavailable
	}

	switch statusCode {
	case http.StatusOK:
		return fallback.NodeReady
	case http.StatusPartialContent:
		return syncingStatus(ctx, h)
	default:
		return fallback.NodeUnavailable
	}
}

// syncingStatus tells whether a node that is not ready is syncing or optimistic.
// It returns NodeNotReady if the node does not tell.
func syncingStatus(ctx context.Context, h rest.Handler) fallback.NodeStatus {
	resp := structs.SyncStatusResponse{}
	if err := h.Get(ctx, "/eth/v1/node/syncing", &resp); err != nil {
		log.WithError(err).WithField("url", api.RedactEndpoint(h.Host())).Debug("Failed to get sync status of node")
		return fallback.NodeNotReady
	}

	if resp.Data == nil {
		return fallback.NodeNotReady
	}

	if resp.Data.IsSyncing {
		return fallback.NodeSyncing
	}

	if resp.Data.IsOptimistic {
		return fallback.NodeOptimistic
	}

	return fallback.NodeNotReady
}

func NewNodeClientWithFallback(provider rest.RestConnectionProvider, fallbackClient iface.NodeClient) iface.NodeClient {
	handler := provider.Handler()
	b := &beaconApiNodeClient{
		handler:         handler,
		fallbackClient:  fallbackClient,
		genesisProvider: &beaconApiGenesisProvider{handler: handler},
	}
	return b
}
