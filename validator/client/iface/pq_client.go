package iface

import (
	"context"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type (
	// PQBlockContents is a block of the PQ fork to sign, with the envelope of its payload and the data of its blobs.
	PQBlockContents struct {
		Block     *ethpb.BeaconBlockPQ
		Envelope  *ethpb.ExecutionPayloadEnvelopePQ
		KzgProofs [][]byte
		Blobs     [][]byte
	}

	// ValidatorPQRegistration is the EIP-8483 registration of the validator of index `Index` and BLS public key
	// `BLSPubkey`: the leanXMSS public key and VRF root it switches to at the PQ fork. `SourceAddress` is the execution
	// address that sent the registration.
	ValidatorPQRegistration struct {
		Index         primitives.ValidatorIndex
		BLSPubkey     [fieldparams.BLSPubkeyLength]byte
		XMSSPubkey    [fieldparams.XMSSPubkeyLength]byte
		VRFRoot       [fieldparams.VRFNodeLength]byte
		SourceAddress [fieldparams.FeeRecipientLength]byte
	}

	// PQValidatorClient is the part of the validator client specific to the PQ fork.
	// Only the REST validator client implements it, when it is built with `WithPQKeys`.
	PQValidatorClient interface {
		// SubmitAttestationsPQ submits signed attestations.
		SubmitAttestationsPQ(ctx context.Context, attestations []*ethpb.SingleAttestationPQ) error

		// ProduceBlockPQ returns the block to propose at `slot`, with the envelope of its payload.
		// `randaoReveal` is the SSZ encoded VRF proof of `slot`.
		ProduceBlockPQ(ctx context.Context, slot primitives.Slot, randaoReveal []byte, graffiti []byte) (*PQBlockContents, error)

		// PublishBlockPQ publishes a signed block.
		PublishBlockPQ(ctx context.Context, block *ethpb.SignedBeaconBlockPQ) error

		// PublishEnvelopePQ publishes the signed envelope of the payload of a block, with the data of its blobs.
		PublishEnvelopePQ(ctx context.Context, envelope *ethpb.SignedExecutionPayloadEnvelopePQ, kzgProofs, blobs [][]byte) error

		// SubmitPayloadAttestationsPQ submits signed payload attestations.
		SubmitPayloadAttestationsPQ(ctx context.Context, messages []*ethpb.PayloadAttestationMessagePQ) error

		// SubmitProposerPreferencesPQ submits signed proposer preferences.
		SubmitProposerPreferencesPQ(ctx context.Context, preferences []*ethpb.SignedProposerPreferencesPQ) error

		// ValidatorPQRegistrations returns the EIP-8483 registrations, in the head state, of the validators of indices
		// `indices`. A validator without one has no entry. Registrations only exist between the Hegota and the PQ
		// forks: before Hegota, none is accepted, and at the PQ fork, they become the keys of the validators.
		// It relies on a made up beacon API endpoint, that no beacon node serves yet.
		ValidatorPQRegistrations(ctx context.Context, indices []primitives.ValidatorIndex) ([]*ValidatorPQRegistration, error)
	}
)
