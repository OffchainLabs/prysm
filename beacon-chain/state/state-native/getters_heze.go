package state_native

import (
	"slices"

	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

// ValidatorPQRegistrations returns the validator PQ registrations. The returned slice belongs
// to the caller, but its entries are shared with the state and must not be modified.
func (b *BeaconState) ValidatorPQRegistrations() ([]*ethpb.ValidatorPQRegistration, error) {
	if b.version < version.Heze {
		return nil, errNotSupported("ValidatorPQRegistrations", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return slices.Clone(b.validatorPQRegistrations), nil
}

// BuilderPQRegistrations returns the builder PQ registrations. The returned slice belongs
// to the caller, but its entries are shared with the state and must not be modified.
func (b *BeaconState) BuilderPQRegistrations() ([]*ethpb.BuilderPQRegistration, error) {
	if b.version < version.Heze {
		return nil, errNotSupported("BuilderPQRegistrations", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return slices.Clone(b.builderPQRegistrations), nil
}
