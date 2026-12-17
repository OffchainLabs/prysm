package state_native

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

// Callers hold the write lock and must not mutate the old slice or its entries, other states may share them.
func (b *BeaconState) replaceSharedField(field types.FieldIndex) {
	b.sharedFieldReferences[field].MinusRef()
	b.sharedFieldReferences[field] = stateutil.NewRef(1)
	b.markFieldAsDirty(field)
}

// SetValidatorPQRegistration inserts or overwrites the PQ registration of reg.ValidatorIndex.
// A registration whose target is the validator itself is rejected when another validator
// already registered the same PQ public key. A registration whose target is another validator
// (a consolidation) is rejected when that target has not registered for itself.
// It reports whether the registration was written.
func (b *BeaconState) SetValidatorPQRegistration(reg *ethpb.ValidatorPQRegistration) (bool, error) {
	if b.version < version.Heze {
		return false, errNotSupported("SetValidatorPQRegistration", b.version)
	}

	if reg == nil {
		return false, errors.New("nil validator pq registration")
	}

	if len(reg.PqData) != fieldparams.ValidatorPQDataLength {
		return false, fmt.Errorf("invalid validator pq data length %d", len(reg.PqData))
	}

	if len(reg.SweepThreshold) != fieldparams.SweepThresholdLength {
		return false, fmt.Errorf("invalid sweep threshold length %d", len(reg.SweepThreshold))
	}

	b.lock.Lock()
	defer b.lock.Unlock()

	isConsolidation := reg.TargetIndex != reg.ValidatorIndex
	targetRegistered := false
	own := -1
	for i, r := range b.validatorPQRegistrations {
		if r.ValidatorIndex == reg.ValidatorIndex {
			own = i
			continue
		}

		if isConsolidation {
			if r.ValidatorIndex == reg.TargetIndex && r.TargetIndex == r.ValidatorIndex {
				targetRegistered = true
			}
			continue
		}

		if bytes.Equal(r.PqData[:fieldparams.PQPubkeyLength], reg.PqData[:fieldparams.PQPubkeyLength]) {
			return false, nil
		}
	}

	if isConsolidation && !targetRegistered {
		return false, nil
	}

	entry := reg.Copy()
	regs := slices.Clone(b.validatorPQRegistrations)
	if own >= 0 {
		regs[own] = entry
	} else {
		regs = append(regs, entry)
	}
	b.validatorPQRegistrations = regs
	b.replaceSharedField(types.ValidatorPQRegistrations)
	return true, nil
}

func (b *BeaconState) RemoveValidatorPQRegistration(idx primitives.ValidatorIndex) error {
	if b.version < version.Heze {
		return errNotSupported("RemoveValidatorPQRegistration", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	i := slices.IndexFunc(b.validatorPQRegistrations, func(r *ethpb.ValidatorPQRegistration) bool { return r.ValidatorIndex == idx })
	if i < 0 {
		return nil
	}
	// Spec moves the last entry into the gap, the order feeds the state root.
	regs := slices.Clone(b.validatorPQRegistrations)
	last := len(regs) - 1
	regs[i] = regs[last]
	b.validatorPQRegistrations = regs[:last]
	b.replaceSharedField(types.ValidatorPQRegistrations)
	return nil
}

// SetBuilderPQRegistration inserts or overwrites the PQ registration of the builder with the given
// public key, recording slot as the slot of the write. It is rejected when any builder already
// registered the same PQ data. It reports whether the registration was written.
func (b *BeaconState) SetBuilderPQRegistration(pubkey [fieldparams.BLSPubkeyLength]byte, pqData [fieldparams.BuilderPQDataLength]byte, slot primitives.Slot) (bool, error) {
	if b.version < version.Heze {
		return false, errNotSupported("SetBuilderPQRegistration", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	own := -1
	for i, r := range b.builderPQRegistrations {
		if bytes.Equal(r.PqData, pqData[:]) {
			return false, nil
		}
		if bytes.Equal(r.BuilderPubkey, pubkey[:]) {
			own = i
		}
	}
	entry := &ethpb.BuilderPQRegistration{BuilderPubkey: pubkey[:], PqData: pqData[:], Slot: slot}
	regs := slices.Clone(b.builderPQRegistrations)
	if own >= 0 {
		regs[own] = entry
	} else {
		regs = append(regs, entry)
	}
	b.builderPQRegistrations = regs
	b.replaceSharedField(types.BuilderPQRegistrations)
	return true, nil
}

func (b *BeaconState) RemoveBuilderPQRegistration(pubkey [fieldparams.BLSPubkeyLength]byte) error {
	if b.version < version.Heze {
		return errNotSupported("RemoveBuilderPQRegistration", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	i := slices.IndexFunc(b.builderPQRegistrations, func(r *ethpb.BuilderPQRegistration) bool { return bytes.Equal(r.BuilderPubkey, pubkey[:]) })
	if i < 0 {
		return nil
	}
	// Spec moves the last entry into the gap, the order feeds the state root.
	regs := slices.Clone(b.builderPQRegistrations)
	last := len(regs) - 1
	regs[i] = regs[last]
	b.builderPQRegistrations = regs[:last]
	b.replaceSharedField(types.BuilderPQRegistrations)
	return nil
}

func (b *BeaconState) SetValidatorPQRegistrations(regs []*ethpb.ValidatorPQRegistration) error {
	if b.version < version.Heze {
		return errNotSupported("SetValidatorPQRegistrations", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	b.validatorPQRegistrations = regs
	b.replaceSharedField(types.ValidatorPQRegistrations)
	return nil
}

func (b *BeaconState) SetBuilderPQRegistrations(regs []*ethpb.BuilderPQRegistration) error {
	if b.version < version.Heze {
		return errNotSupported("SetBuilderPQRegistrations", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	b.builderPQRegistrations = regs
	b.replaceSharedField(types.BuilderPQRegistrations)
	return nil
}
