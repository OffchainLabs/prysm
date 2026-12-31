package state_native

import (
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

func (b *BeaconState) ValidatorPQRegistrations() ([]*ethpb.ValidatorPQRegistration, error) {
	if b.version < version.Heze {
		return nil, errNotSupported("ValidatorPQRegistrations", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return ethpb.CopySlice(b.validatorPQRegistrations), nil
}

func (b *BeaconState) BuilderPQRegistrations() ([]*ethpb.BuilderPQRegistration, error) {
	if b.version < version.Heze {
		return nil, errNotSupported("BuilderPQRegistrations", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return ethpb.CopySlice(b.builderPQRegistrations), nil
}
