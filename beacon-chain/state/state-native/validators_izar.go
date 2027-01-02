package state_native

import (
	"iter"
	"runtime"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/fieldtrie"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	multi_value_slice "github.com/OffchainLabs/prysm/v7/container/multi-value-slice"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
)

type MultiValueValidatorsIzar = multi_value_slice.Slice[stateutil.CompactValidatorIzar]

func newMultiValueValidatorsIzar(vals []stateutil.CompactValidatorIzar) *MultiValueValidatorsIzar {
	mv := &MultiValueValidatorsIzar{}
	mv.Init(vals)
	multiValueCountGauge.WithLabelValues(types.Validators.String()).Inc()
	runtime.SetFinalizer(mv, validatorsIzarFinalizer)
	return mv
}

func validatorsIzarFinalizer(m *MultiValueValidatorsIzar) {
	multiValueCountGauge.WithLabelValues(types.Validators.String()).Dec()
}

func (b *BeaconState) validatorsIzarRootSelector(field types.FieldIndex) ([32]byte, error) {
	elements := multi_value_slice.MultiValueSliceComposite[stateutil.CompactValidatorIzar]{
		Identifiable:    b,
		MultiValueSlice: b.validatorsIzarMultiValue,
	}
	if b.rebuildTrie[field] {
		if err := b.resetFieldTrieWithMode(field, elements, fieldparams.ValidatorRegistryLimit, fieldtrie.MerkleModeProgressive); err != nil {
			return [32]byte{}, err
		}
		delete(b.rebuildTrie, field)
		return b.stateFieldLeaves[field].TrieRoot()
	}
	return b.recomputeFieldTrie(field, elements)
}

func (b *BeaconState) VrfRootAtIndex(idx primitives.ValidatorIndex) ([fieldparams.VRFNodeLength]byte, error) {
	if b.version < version.Izar {
		return [fieldparams.VRFNodeLength]byte{}, errNotSupported("VrfRootAtIndex", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	v, err := b.validatorsIzarMultiValue.At(b, uint64(idx))
	if err != nil {
		return [fieldparams.VRFNodeLength]byte{}, err
	}
	return v.VrfRoot, nil
}

func (b *BeaconState) AppendValidatorIzar(val *ethpb.ValidatorIzar) error {
	if b.version < version.Izar {
		return errNotSupported("AppendValidatorIzar", b.version)
	}
	compactValidator := stateutil.CompactValidatorIzarFromProto(val)
	b.validatorsIzarMultiValue.Append(b, compactValidator)
	valIdx := primitives.ValidatorIndex(b.validatorsIzarMultiValue.Len(b) - 1)

	b.lock.Lock()
	defer b.lock.Unlock()

	b.valMapHandler.Set(stateutil.PadXMSSPubkey(compactValidator.PublicKey[:]), valIdx)
	b.markFieldAsDirty(types.Validators)
	b.addDirtyIndices(types.Validators, []uint64{uint64(valIdx)})
	return nil
}

func (b *BeaconState) validatorsIzarVal() []*ethpb.ValidatorIzar {
	if b.validatorsIzarMultiValue == nil {
		return nil
	}
	return stateutil.CompactValidatorsToProtoIzar(b.validatorsIzarMultiValue.Value(b))
}

func (b *BeaconState) validatorsLegacyValIzar() []*ethpb.Validator {
	if b.validatorsIzarMultiValue == nil {
		return nil
	}
	v := b.validatorsIzarMultiValue.Value(b)
	res := make([]*ethpb.Validator, len(v))
	for i := range v {
		res[i] = v[i].ToLegacyProto()
	}
	return res
}

func (b *BeaconState) validatorsReadOnlyValIzar() []state.ReadOnlyValidator {
	if b.validatorsIzarMultiValue == nil {
		return nil
	}
	v := b.validatorsIzarMultiValue.Value(b)

	backing := make([]readOnlyValidatorIzar, len(v))
	res := make([]state.ReadOnlyValidator, len(v))
	for i := range v {
		backing[i].validator = v[i]
		res[i] = &backing[i]
	}
	return res
}

func (b *BeaconState) validatorsReadOnlySeqIzar() iter.Seq2[primitives.ValidatorIndex, state.ReadOnlyValidator] {
	return func(yield func(primitives.ValidatorIndex, state.ReadOnlyValidator) bool) {
		b.lock.RLock()
		defer b.lock.RUnlock()

		if b.validatorsIzarMultiValue == nil {
			return
		}

		rov := new(readOnlyValidatorIzar)
		for i := range b.validatorsIzarMultiValue.Len(b) {
			v, err := b.validatorsIzarMultiValue.At(b, uint64(i))
			if err != nil {
				log.WithError(err).WithField("index", i).Error("Failed to get validator, should never happen")
				return
			}

			rov.validator = v
			if !yield(primitives.ValidatorIndex(i), rov) {
				return
			}
		}
	}
}

func (b *BeaconState) validatorsLenIzar() int {
	if b.validatorsIzarMultiValue == nil {
		return 0
	}
	return b.validatorsIzarMultiValue.Len(b)
}

func (b *BeaconState) effectiveBalanceSumIzar(idxs []primitives.ValidatorIndex) (uint64, error) {
	var sum uint64
	for _, idx := range idxs {
		v, err := b.validatorAtIzar(uint64(idx))
		if err != nil {
			return 0, errors.Wrap(err, "validators multi value at index")
		}
		sum += v.EffectiveBalance
	}
	return sum, nil
}

func (b *BeaconState) validatorAtIzar(idx uint64) (stateutil.CompactValidatorIzar, error) {
	if b.validatorsIzarMultiValue == nil {
		return stateutil.CompactValidatorIzar{}, state.ErrNilValidatorsInState
	}
	return b.validatorsIzarMultiValue.At(b, idx)
}

// Izar never rewrites the key, VRF root, address, version or balance limit, so only the other fields are taken.
func (b *BeaconState) updateValidatorIzar(idx uint64, val *ethpb.Validator) error {
	current, err := b.validatorsIzarMultiValue.At(b, idx)
	if err != nil {
		return errors.Wrap(err, "could not read validator")
	}
	current.EffectiveBalance = val.EffectiveBalance
	current.Slashed = val.Slashed
	current.ActivationEligibilityEpoch = val.ActivationEligibilityEpoch
	current.ActivationEpoch = val.ActivationEpoch
	current.ExitEpoch = val.ExitEpoch
	current.WithdrawableEpoch = val.WithdrawableEpoch
	return b.validatorsIzarMultiValue.UpdateAt(b, idx, current)
}

func (b *BeaconState) updateValidatorAtIndexIzar(idx primitives.ValidatorIndex, val *ethpb.Validator) error {
	if err := b.updateValidatorIzar(uint64(idx), val); err != nil {
		return errors.Wrap(err, "could not update validator")
	}

	b.lock.Lock()
	defer b.lock.Unlock()

	b.markFieldAsDirty(types.Validators)
	b.addDirtyIndices(types.Validators, []uint64{uint64(idx)})
	return nil
}

func (b *BeaconState) applyToEveryValidatorIzar(f func(idx int, val state.ReadOnlyValidator) (*ethpb.Validator, error)) error {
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

	ro := new(readOnlyValidatorIzar)
	for i := range b.validatorsIzarMultiValue.Len(b) {
		v, err := b.validatorsIzarMultiValue.At(b, uint64(i))
		if err != nil {
			return err
		}
		ro.validator = v
		newVal, err := f(i, ro)
		if err != nil {
			return err
		}
		if newVal != nil {
			if err := b.updateValidatorIzar(uint64(i), newVal); err != nil {
				return errors.Wrapf(err, "could not update validator at index %d", i)
			}
			changedVals = append(changedVals, uint64(i))
		}
	}
	return nil
}
