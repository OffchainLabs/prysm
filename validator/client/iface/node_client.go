package iface

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/api/fallback"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/golang/protobuf/ptypes/empty"
)

type NodeClient interface {
	SyncStatus(ctx context.Context, in *empty.Empty) (*ethpb.SyncStatus, error)
	Genesis(ctx context.Context, in *empty.Empty) (*ethpb.Genesis, error)
	ReadyStatus(ctx context.Context) fallback.NodeStatus
}
