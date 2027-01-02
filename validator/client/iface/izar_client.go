package iface

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type (
	IzarBlockContents struct {
		Block     *ethpb.BeaconBlockIzar
		Envelope  *ethpb.ExecutionPayloadEnvelopeIzar
		KzgProofs [][]byte
		Blobs     [][]byte
	}

	// Only the REST validator client implements it, when built with WithIzarKeys.
	IzarValidatorClient interface {
		SubmitAttestationsIzar(ctx context.Context, attestations []*ethpb.SingleAttestationIzar) error
		ProduceBlockIzar(ctx context.Context, slot primitives.Slot, randaoReveal []byte, graffiti []byte) (*IzarBlockContents, error)
		PublishBlockIzar(ctx context.Context, block *ethpb.SignedBeaconBlockIzar) error
		PublishEnvelopeIzar(ctx context.Context, envelope *ethpb.SignedExecutionPayloadEnvelopeIzar, kzgProofs, blobs [][]byte) error
		SubmitPayloadAttestationsIzar(ctx context.Context, messages []*ethpb.PayloadAttestationMessageIzar) error
		SubmitProposerPreferencesIzar(ctx context.Context, preferences []*ethpb.SignedProposerPreferencesIzar) error
	}
)
