package state_native

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
)

// SetValidators for the beacon state. Updates the entire
// to a new value by overwriting the previous one.
func (b *BeaconState) SetValidators(val []*ethpb.Validator) error {
	b.lock.Lock()
	defer b.lock.Unlock()

	if b.validatorsMultiValue != nil {
		b.validatorsMultiValue.Detach(b)
	}
	b.validatorsMultiValue = NewMultiValueValidators(val)

	b.markFieldAsDirty(types.Validators)
	b.rebuildTrie[types.Validators] = true
	b.valMapHandler = stateutil.NewValMapHandler(val)
	return nil
}

// ApplyToEveryValidator applies the provided callback function to each validator in the
// validator registry.
func (b *BeaconState) ApplyToEveryValidator(f func(idx int, val state.ReadOnlyValidator) (*ethpb.Validator, error)) error {
	var changedVals []uint64
	defer func() {
		if len(changedVals) == 0 {
			return
		}
		b.lock.Lock()
		defer b.lock.Unlock()
		b.markFieldAsDirty(types.Validators)
		b.addDirtyIndices(types.Validators, changedVals)
	}()

	l := b.validatorsMultiValue.Len(b)
	ro := new(readOnlyValidator)
	for i := range l {
		v, err := b.validatorsMultiValue.At(b, uint64(i))
		if err != nil {
			return err
		}
		ro.validator = v
		newVal, err := f(i, ro)
		if err != nil {
			return err
		}
		if newVal != nil {
			compactValidator := stateutil.CompactValidatorFromProto(newVal)
			compactValidator.PQ, compactValidator.VrfRoot = v.PQ, v.VrfRoot
			compactValidator.Version, compactValidator.MaxEffectiveBalance = v.Version, v.MaxEffectiveBalance
			if err := b.validatorsMultiValue.UpdateAt(b, uint64(i), compactValidator); err != nil {
				return errors.Wrapf(err, "could not update validator at index %d", i)
			}
			changedVals = append(changedVals, uint64(i))
		}
	}

	return nil
}

// UpdateValidatorAtIndex for the beacon state. Updates the validator
// at a specific index to a new value.
func (b *BeaconState) UpdateValidatorAtIndex(idx primitives.ValidatorIndex, val *ethpb.Validator) error {
	compactValidator := stateutil.CompactValidatorFromProto(val)
	if b.version == version.PQ {
		current, err := b.validatorsMultiValue.At(b, uint64(idx))
		if err != nil {
			return errors.Wrap(err, "could not read validator")
		}
		compactValidator.PQ, compactValidator.VrfRoot = current.PQ, current.VrfRoot
		compactValidator.Version, compactValidator.MaxEffectiveBalance = current.Version, current.MaxEffectiveBalance
	}
	if err := b.validatorsMultiValue.UpdateAt(b, uint64(idx), compactValidator); err != nil {
		return errors.Wrap(err, "could not update validator")
	}

	b.lock.Lock()
	defer b.lock.Unlock()

	b.markFieldAsDirty(types.Validators)
	b.addDirtyIndices(types.Validators, []uint64{uint64(idx)})
	return nil
}

// SetBalances for the beacon state. Updates the entire
// list to a new value by overwriting the previous one.
func (b *BeaconState) SetBalances(val []uint64) error {
	b.lock.Lock()
	defer b.lock.Unlock()

	if b.balancesMultiValue != nil {
		b.balancesMultiValue.Detach(b)
	}
	b.balancesMultiValue = NewMultiValueBalances(val)

	b.markFieldAsDirty(types.Balances)
	b.rebuildTrie[types.Balances] = true
	return nil
}

// UpdateBalancesAtIndex for the beacon state. This method updates the balance
// at a specific index to a new value.
func (b *BeaconState) UpdateBalancesAtIndex(idx primitives.ValidatorIndex, val uint64) error {
	if err := b.balancesMultiValue.UpdateAt(b, uint64(idx), val); err != nil {
		return errors.Wrap(err, "could not update balances")
	}

	b.lock.Lock()
	defer b.lock.Unlock()

	b.markFieldAsDirty(types.Balances)
	b.addDirtyIndices(types.Balances, []uint64{uint64(idx)})
	return nil
}

// SetSlashings for the beacon state. Updates the entire
// list to a new value by overwriting the previous one.
func (b *BeaconState) SetSlashings(val []uint64) error {
	b.lock.Lock()
	defer b.lock.Unlock()

	b.sharedFieldReferences[types.Slashings].MinusRef()
	b.sharedFieldReferences[types.Slashings] = stateutil.NewRef(1)

	b.slashings = val
	b.markFieldAsDirty(types.Slashings)
	return nil
}

// UpdateSlashingsAtIndex for the beacon state. Updates the slashings
// at a specific index to a new value.
func (b *BeaconState) UpdateSlashingsAtIndex(idx, val uint64) error {
	if uint64(len(b.slashings)) <= idx {
		return errors.Errorf("invalid index provided %d", idx)
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	s := b.slashings
	if b.sharedFieldReferences[types.Slashings].Refs() > 1 {
		s = b.slashingsVal()
		b.sharedFieldReferences[types.Slashings].MinusRef()
		b.sharedFieldReferences[types.Slashings] = stateutil.NewRef(1)
	}

	s[idx] = val

	b.slashings = s

	b.markFieldAsDirty(types.Slashings)
	return nil
}

// AppendValidator for the beacon state. Appends the new value
// to the end of list.
func (b *BeaconState) AppendValidator(val *ethpb.Validator) error {
	compactValidator := stateutil.CompactValidatorFromProto(val)
	b.validatorsMultiValue.Append(b, compactValidator)
	valIdx := primitives.ValidatorIndex(b.validatorsMultiValue.Len(b) - 1)

	b.lock.Lock()
	defer b.lock.Unlock()

	b.valMapHandler.Set(bytesutil.ToBytes48(val.PublicKey), valIdx)
	b.markFieldAsDirty(types.Validators)
	b.addDirtyIndices(types.Validators, []uint64{uint64(valIdx)})
	return nil
}

// AppendBalance for the beacon state. Appends the new value
// to the end of list.
func (b *BeaconState) AppendBalance(bal uint64) error {
	b.balancesMultiValue.Append(b, bal)
	balIdx := uint64(b.balancesMultiValue.Len(b) - 1)

	b.lock.Lock()
	defer b.lock.Unlock()

	b.markFieldAsDirty(types.Balances)
	b.addDirtyIndices(types.Balances, []uint64{balIdx})
	return nil
}

// AppendInactivityScore for the beacon state.
func (b *BeaconState) AppendInactivityScore(s uint64) error {
	if b.version == version.Phase0 {
		return errNotSupported("AppendInactivityScore", b.version)
	}

	b.inactivityScoresMultiValue.Append(b, s)

	b.lock.Lock()
	defer b.lock.Unlock()

	b.markFieldAsDirty(types.InactivityScores)
	return nil
}

// SetInactivityScores for the beacon state. Updates the entire
// list to a new value by overwriting the previous one.
func (b *BeaconState) SetInactivityScores(val []uint64) error {
	b.lock.Lock()
	defer b.lock.Unlock()

	if b.version == version.Phase0 {
		return errNotSupported("SetInactivityScores", b.version)
	}

	if b.inactivityScoresMultiValue != nil {
		b.inactivityScoresMultiValue.Detach(b)
	}
	b.inactivityScoresMultiValue = NewMultiValueInactivityScores(val)

	b.markFieldAsDirty(types.InactivityScores)
	return nil
}
