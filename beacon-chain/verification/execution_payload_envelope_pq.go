package verification

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/pkg/errors"
)

func verifyPayloadEnvelopeSignaturePQ(e interfaces.ROSignedExecutionPayloadEnvelope, pubkey []byte, fork *ethpb.Fork, epoch primitives.Epoch, genesisValidatorsRoot, sig []byte) error {
	domain, err := signing.Domain(fork, epoch, params.BeaconConfig().DomainBeaconBuilder, genesisValidatorsRoot)
	if err != nil {
		return errors.Wrap(err, "failed to compute signing domain")
	}
	root, err := e.SigningRoot(domain)
	if err != nil {
		return errors.Wrap(err, "failed to compute signing root")
	}
	return pq.VerifyXMSS(pubkey, root, sig)
}
