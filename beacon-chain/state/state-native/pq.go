package state_native

import (
	"fmt"
	"slices"

	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
)

func (b *BeaconState) VrfRootAtIndex(idx primitives.ValidatorIndex) ([fieldparams.VRFNodeLength]byte, error) {
	if b.version != version.PQ {
		return [fieldparams.VRFNodeLength]byte{}, errNotSupported("VrfRootAtIndex", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	v, err := b.validatorsMultiValue.At(b, uint64(idx))
	if err != nil {
		return [fieldparams.VRFNodeLength]byte{}, err
	}
	return v.VrfRoot, nil
}

func (b *BeaconState) AppendValidatorPQ(val *ethpb.Validator, vrfRoot [fieldparams.VRFNodeLength]byte, maxEffectiveBalance uint64) error {
	if b.version != version.PQ {
		return errNotSupported("AppendValidatorPQ", b.version)
	}
	compactValidator := stateutil.CompactValidatorFromProto(val)
	compactValidator.PQ, compactValidator.VrfRoot, compactValidator.MaxEffectiveBalance = true, vrfRoot, maxEffectiveBalance
	b.validatorsMultiValue.Append(b, compactValidator)
	valIdx := primitives.ValidatorIndex(b.validatorsMultiValue.Len(b) - 1)

	b.lock.Lock()
	defer b.lock.Unlock()

	b.valMapHandler.Set(bytesutil.ToBytes48(val.PublicKey), valIdx)
	b.markFieldAsDirty(types.Validators)
	b.addDirtyIndices(types.Validators, []uint64{uint64(valIdx)})
	return nil
}

func (b *BeaconState) SetMaxEffectiveBalanceAtIndex(idx primitives.ValidatorIndex, maxEffectiveBalance uint64) error {
	if b.version != version.PQ {
		return errNotSupported("SetMaxEffectiveBalanceAtIndex", b.version)
	}
	current, err := b.validatorsMultiValue.At(b, uint64(idx))
	if err != nil {
		return errors.Wrap(err, "could not read validator")
	}
	current.MaxEffectiveBalance = maxEffectiveBalance
	if err := b.validatorsMultiValue.UpdateAt(b, uint64(idx), current); err != nil {
		return errors.Wrap(err, "could not update validator")
	}

	b.lock.Lock()
	defer b.lock.Unlock()

	b.markFieldAsDirty(types.Validators)
	b.addDirtyIndices(types.Validators, []uint64{uint64(idx)})
	return nil
}

// Spec: get_total_core_balance and get_core_target_balance
func (b *BeaconState) unrealizedCheckpointBalancesPQ(cp, pp []byte, previousEpoch, currentEpoch primitives.Epoch) (uint64, uint64, uint64, error) {
	current, err := b.attestingSetVal(currentEpoch)
	if err != nil {
		return 0, 0, 0, err
	}
	previous, err := b.attestingSetVal(previousEpoch)
	if err != nil {
		return 0, 0, 0, err
	}
	return stateutil.UnrealizedCheckpointBalancesPQ(cp, pp, stateutil.NewValMultiValueSliceReader(b.validatorsMultiValue, b),
		current.Core, previous.Core)
}

// Spec: get_attesting_set
func (b *BeaconState) AttestingSet(epoch primitives.Epoch) (*ethpb.AttestingSet, error) {
	if b.version != version.PQ {
		return nil, errNotSupported("AttestingSet", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return b.attestingSetVal(epoch)
}

func (b *BeaconState) attestingSetVal(epoch primitives.Epoch) (*ethpb.AttestingSet, error) {
	if len(b.attestingSets) != fieldparams.AttestingSetEpochs {
		return nil, fmt.Errorf("invalid attesting sets size: got %d want %d", len(b.attestingSets), fieldparams.AttestingSetEpochs)
	}
	set := b.attestingSets[epoch%fieldparams.AttestingSetEpochs]
	if set == nil || set.Epoch != epoch {
		return nil, fmt.Errorf("state at slot %d does not hold the attesting set of epoch %d", b.slot, epoch)
	}
	return set.Copy(), nil
}

func (b *BeaconState) SetAttestingSet(set *ethpb.AttestingSet) error {
	if b.version != version.PQ {
		return errNotSupported("SetAttestingSet", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	if len(b.attestingSets) != fieldparams.AttestingSetEpochs {
		return fmt.Errorf("invalid attesting sets size: got %d want %d", len(b.attestingSets), fieldparams.AttestingSetEpochs)
	}
	b.sharedFieldReferences[types.AttestingSets].MinusRef()
	b.sharedFieldReferences[types.AttestingSets] = stateutil.NewRef(1)

	sets := slices.Clone(b.attestingSets)
	sets[set.Epoch%fieldparams.AttestingSetEpochs] = set.Copy()
	b.attestingSets = sets
	b.markFieldAsDirty(types.AttestingSets)
	return nil
}

func (b *BeaconState) CoreEntryBalance() (primitives.Gwei, error) {
	if b.version != version.PQ {
		return 0, errNotSupported("CoreEntryBalance", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return b.coreEntryBalance, nil
}

func (b *BeaconState) SetCoreEntryBalance(balance primitives.Gwei) error {
	if b.version != version.PQ {
		return errNotSupported("SetCoreEntryBalance", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	b.coreEntryBalance = balance
	b.markFieldAsDirty(types.CoreEntryBalance)
	return nil
}

// Entries are never mutated in place, so only the slice is copied.
func (b *BeaconState) ValidatorPreregistrations() ([]*ethpb.ValidatorPreregistration, error) {
	if b.version != version.PQ {
		return nil, errNotSupported("ValidatorPreregistrations", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return slices.Clone(b.validatorPreregistrations), nil
}

func (b *BeaconState) SetValidatorPreregistrations(val []*ethpb.ValidatorPreregistration) error {
	if b.version != version.PQ {
		return errNotSupported("SetValidatorPreregistrations", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	b.sharedFieldReferences[types.ValidatorPreregistrations].MinusRef()
	b.sharedFieldReferences[types.ValidatorPreregistrations] = stateutil.NewRef(1)
	b.validatorPreregistrations = val
	b.markFieldAsDirty(types.ValidatorPreregistrations)
	return nil
}

func (b *BeaconState) BuilderPreregistrations() ([]*ethpb.BuilderPreregistration, error) {
	if b.version != version.PQ {
		return nil, errNotSupported("BuilderPreregistrations", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return slices.Clone(b.builderPreregistrations), nil
}

func (b *BeaconState) SetBuilderPreregistrations(val []*ethpb.BuilderPreregistration) error {
	if b.version != version.PQ {
		return errNotSupported("SetBuilderPreregistrations", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	b.sharedFieldReferences[types.BuilderPreregistrations].MinusRef()
	b.sharedFieldReferences[types.BuilderPreregistrations] = stateutil.NewRef(1)
	b.builderPreregistrations = val
	b.markFieldAsDirty(types.BuilderPreregistrations)
	return nil
}
