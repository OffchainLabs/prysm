package state_native

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
)

// AppendValidatorPQRegistration appends a validator PQ registration. The state takes
// ownership of the registration, which must not be modified afterwards.
func (b *BeaconState) AppendValidatorPQRegistration(reg *ethpb.ValidatorPQRegistration) error {
	if b.version < version.Heze {
		return errNotSupported("AppendValidatorPQRegistration", b.version)
	}
	if reg == nil {
		return errors.New("cannot append nil validator pq registration")
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	regs := b.unsharedValidatorPQRegistrations(1)
	b.validatorPQRegistrations = append(regs, reg)
	b.markFieldAsDirty(types.ValidatorPQRegistrations)
	b.addDirtyIndices(types.ValidatorPQRegistrations, []uint64{uint64(len(regs))})
	return nil
}

// UpdateValidatorPQRegistrationAtIndex replaces the validator PQ registration at the given
// position of the list. The state takes ownership of the registration, which must not be
// modified afterwards.
func (b *BeaconState) UpdateValidatorPQRegistrationAtIndex(idx uint64, reg *ethpb.ValidatorPQRegistration) error {
	if b.version < version.Heze {
		return errNotSupported("UpdateValidatorPQRegistrationAtIndex", b.version)
	}
	if reg == nil {
		return errors.New("cannot set nil validator pq registration")
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	if idx >= uint64(len(b.validatorPQRegistrations)) {
		return errors.Errorf("validator pq registration index %d out of bounds for %d registrations", idx, len(b.validatorPQRegistrations))
	}
	b.validatorPQRegistrations = b.unsharedValidatorPQRegistrations(0)
	b.validatorPQRegistrations[idx] = reg
	b.markFieldAsDirty(types.ValidatorPQRegistrations)
	b.addDirtyIndices(types.ValidatorPQRegistrations, []uint64{idx})
	return nil
}

func (b *BeaconState) unsharedValidatorPQRegistrations(extra int) []*ethpb.ValidatorPQRegistration {
	if b.sharedFieldReferences[types.ValidatorPQRegistrations].Refs() == 1 {
		return b.validatorPQRegistrations
	}
	regs := make([]*ethpb.ValidatorPQRegistration, len(b.validatorPQRegistrations), len(b.validatorPQRegistrations)+extra)
	copy(regs, b.validatorPQRegistrations)
	b.sharedFieldReferences[types.ValidatorPQRegistrations].MinusRef()
	b.sharedFieldReferences[types.ValidatorPQRegistrations] = stateutil.NewRef(1)
	return regs
}

// SetBuilderPQRegistrations replaces the builder PQ registrations. The state takes
// ownership of the slice and of its entries, which must not be modified afterwards.
func (b *BeaconState) SetBuilderPQRegistrations(regs []*ethpb.BuilderPQRegistration) error {
	if b.version < version.Heze {
		return errNotSupported("SetBuilderPQRegistrations", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	b.sharedFieldReferences[types.BuilderPQRegistrations].MinusRef()
	b.sharedFieldReferences[types.BuilderPQRegistrations] = stateutil.NewRef(1)
	b.builderPQRegistrations = regs
	b.markFieldAsDirty(types.BuilderPQRegistrations)
	return nil
}
