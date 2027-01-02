package params

import (
	"math/bits"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

func (b *BeaconChainConfig) AttestationSubnetCountAtEpoch(epoch primitives.Epoch) uint64 {
	if epoch >= b.IzarForkEpoch {
		return b.AttestationSubnetCountIzar
	}
	return b.AttestationSubnetCount
}

func (b *BeaconChainConfig) SubnetsPerNodeAtEpoch(epoch primitives.Epoch) uint64 {
	if epoch >= b.IzarForkEpoch {
		return b.SubnetsPerNodeIzar
	}
	return b.SubnetsPerNode
}

// Spec: compute_attestation_subnet_prefix_bits
func (b *BeaconChainConfig) AttestationSubnetPrefixBitsAtEpoch(epoch primitives.Epoch) uint64 {
	if epoch >= b.IzarForkEpoch {
		return uint64(bits.Len64(b.AttestationSubnetCountIzar-1)) + b.AttestationSubnetExtraBits
	}
	return b.AttestationSubnetPrefixBits
}
