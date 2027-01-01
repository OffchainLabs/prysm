package state_native

import (
	"errors"
	"fmt"
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

// AppendValidatorPQRegistration appends a validator PQ registration. The state takes
// ownership of the registration, which must not be modified afterwards.
func (b *BeaconState) AppendValidatorPQRegistration(reg *ethpb.ValidatorPQRegistration) error {
	if b.version < version.Heze || b.version >= version.Izar {
		return errNotSupported("AppendValidatorPQRegistration", b.version)
	}
	if err := validateValidatorPQRegistration(reg); err != nil {
		return err
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	regs := b.validatorPQRegistrations
	if ref := b.sharedFieldReferences[types.ValidatorPQRegistrations]; ref.Refs() > 1 {
		regs = slices.Grow(slices.Clip(regs), 1)
		ref.MinusRef()
		b.sharedFieldReferences[types.ValidatorPQRegistrations] = stateutil.NewRef(1)
	}
	b.validatorPQRegistrations = append(regs, reg)
	b.markFieldAsDirty(types.ValidatorPQRegistrations)
	b.addDirtyIndices(types.ValidatorPQRegistrations, []uint64{uint64(len(regs))})
	return nil
}

// UpdateValidatorPQRegistrationAtIndex replaces the validator PQ registration at the given
// position of the list. The state takes ownership of the registration, which must not be
// modified afterwards.
func (b *BeaconState) UpdateValidatorPQRegistrationAtIndex(idx uint64, reg *ethpb.ValidatorPQRegistration) error {
	if b.version < version.Heze || b.version >= version.Izar {
		return errNotSupported("UpdateValidatorPQRegistrationAtIndex", b.version)
	}
	if err := validateValidatorPQRegistration(reg); err != nil {
		return err
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	if idx >= uint64(len(b.validatorPQRegistrations)) {
		return fmt.Errorf("validator pq registration index %d out of bounds for %d registrations", idx, len(b.validatorPQRegistrations))
	}
	if ref := b.sharedFieldReferences[types.ValidatorPQRegistrations]; ref.Refs() > 1 {
		b.validatorPQRegistrations = slices.Clone(b.validatorPQRegistrations)
		ref.MinusRef()
		b.sharedFieldReferences[types.ValidatorPQRegistrations] = stateutil.NewRef(1)
	}
	b.validatorPQRegistrations[idx] = reg
	b.markFieldAsDirty(types.ValidatorPQRegistrations)
	b.addDirtyIndices(types.ValidatorPQRegistrations, []uint64{idx})
	return nil
}

func validateValidatorPQRegistration(reg *ethpb.ValidatorPQRegistration) error {
	if reg == nil {
		return errors.New("nil validator pq registration")
	}
	if len(reg.PqData) != fieldparams.ValidatorPQDataLength {
		return fmt.Errorf("validator pq data has %d bytes", len(reg.PqData))
	}
	if len(reg.SweepThreshold) != fieldparams.SweepThresholdLength {
		return fmt.Errorf("sweep threshold has %d bytes", len(reg.SweepThreshold))
	}
	return nil
}

// SetBuilderPQRegistrations replaces the builder PQ registrations. The state takes
// ownership of the slice and of its entries, which must not be modified afterwards.
func (b *BeaconState) SetBuilderPQRegistrations(regs []*ethpb.BuilderPQRegistration) error {
	if b.version < version.Heze || b.version >= version.Izar {
		return errNotSupported("SetBuilderPQRegistrations", b.version)
	}
	for i, reg := range regs {
		if reg == nil {
			return fmt.Errorf("nil builder pq registration at position %d", i)
		}
		if len(reg.BuilderPubkey) != fieldparams.BLSPubkeyLength {
			return fmt.Errorf("builder pubkey at position %d has %d bytes", i, len(reg.BuilderPubkey))
		}
		if len(reg.PqData) != fieldparams.BuilderPQDataLength {
			return fmt.Errorf("builder pq data at position %d has %d bytes", i, len(reg.PqData))
		}
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	b.sharedFieldReferences[types.BuilderPQRegistrations].MinusRef()
	b.sharedFieldReferences[types.BuilderPQRegistrations] = stateutil.NewRef(1)
	b.builderPQRegistrations = regs
	b.markFieldAsDirty(types.BuilderPQRegistrations)
	return nil
}
