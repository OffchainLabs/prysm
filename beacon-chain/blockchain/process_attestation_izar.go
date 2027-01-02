package blockchain

import (
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

var errTargetBeforeIzar = errors.New("attestation target is before the Izar fork")

// Spec: validate_on_attestation
func (s *Service) targetBeforeIzar(target primitives.Epoch) bool {
	fork := params.BeaconConfig().IzarForkEpoch
	return target < fork && slots.ToEpoch(s.CurrentSlot()) >= fork
}
