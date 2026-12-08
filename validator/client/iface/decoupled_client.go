package iface

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type (
	DecoupledBlockContents struct {
		Block     *ethpb.BeaconBlockDecoupled
		Envelope  *ethpb.ExecutionPayloadEnvelopePQ
		KzgProofs [][]byte
		Blobs     [][]byte
	}

	// Only the REST validator client implements it, like PQValidatorClient.
	DecoupledValidatorClient interface {
		ProduceBlockDecoupled(ctx context.Context, slot primitives.Slot, randaoReveal []byte, graffiti []byte) (*DecoupledBlockContents, error)
		PublishBlockDecoupled(ctx context.Context, block *ethpb.SignedBeaconBlockDecoupled) error
	}
)
