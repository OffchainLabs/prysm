package state_native

import (
	"iter"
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

// ValidatorPQRegistrationsSeq iterates the validator PQ registrations by position. The state's
// read lock is held for the whole iteration, so the loop must not call mutating state methods,
// and the entries are shared with the state and must not be modified.
func (b *BeaconState) ValidatorPQRegistrationsSeq() iter.Seq2[uint64, *ethpb.ValidatorPQRegistration] {
	return func(yield func(uint64, *ethpb.ValidatorPQRegistration) bool) {
		b.lock.RLock()
		defer b.lock.RUnlock()
		for i, reg := range b.validatorPQRegistrations {
			if !yield(uint64(i), reg) {
				return
			}
		}
	}
}

// NumValidatorPQRegistrations returns the number of validator PQ registrations.
func (b *BeaconState) NumValidatorPQRegistrations() (uint64, error) {
	if b.version < version.Heze {
		return 0, errNotSupported("NumValidatorPQRegistrations", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return uint64(len(b.validatorPQRegistrations)), nil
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

func (b *BeaconState) validatorPQRegistrationsVal() []*ethpb.ValidatorPQRegistration {
	return ethpb.CopySlice(b.validatorPQRegistrations)
}

func (b *BeaconState) builderPQRegistrationsVal() []*ethpb.BuilderPQRegistration {
	return ethpb.CopySlice(b.builderPQRegistrations)
}
