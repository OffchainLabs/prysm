package state_native

import (
	"fmt"
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

// The returned set is shared with the state and must not be modified.
func (b *BeaconState) AttestingSet(epoch primitives.Epoch) (*ethpb.AttestingSet, error) {
	if b.version < version.Izar {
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
	return set, nil
}

func (b *BeaconState) SetAttestingSet(set *ethpb.AttestingSet) error {
	if b.version < version.Izar {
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
	if b.version < version.Izar {
		return 0, errNotSupported("CoreEntryBalance", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return b.coreEntryBalance, nil
}

func (b *BeaconState) SetCoreEntryBalance(balance primitives.Gwei) error {
	if b.version < version.Izar {
		return errNotSupported("SetCoreEntryBalance", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	b.coreEntryBalance = balance
	b.markFieldAsDirty(types.CoreEntryBalance)
	return nil
}

func (b *BeaconState) PendingValidatorDeposits() ([]*ethpb.PendingValidatorDeposit, error) {
	if b.version < version.Izar {
		return nil, errNotSupported("PendingValidatorDeposits", b.version)
	}
	b.lock.RLock()
	defer b.lock.RUnlock()
	return ethpb.CopySlice(b.pendingValidatorDeposits), nil
}

func (b *BeaconState) AppendPendingValidatorDeposit(deposit *ethpb.PendingValidatorDeposit) error {
	if b.version < version.Izar {
		return errNotSupported("AppendPendingValidatorDeposit", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	deposits := b.pendingValidatorDeposits
	if b.sharedFieldReferences[types.PendingValidatorDeposits].Refs() > 1 {
		deposits = slices.Clone(deposits)
		b.sharedFieldReferences[types.PendingValidatorDeposits].MinusRef()
		b.sharedFieldReferences[types.PendingValidatorDeposits] = stateutil.NewRef(1)
	}
	b.pendingValidatorDeposits = append(deposits, deposit)
	b.markFieldAsDirty(types.PendingValidatorDeposits)
	return nil
}

func (b *BeaconState) SetPendingValidatorDeposits(deposits []*ethpb.PendingValidatorDeposit) error {
	if b.version < version.Izar {
		return errNotSupported("SetPendingValidatorDeposits", b.version)
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	b.sharedFieldReferences[types.PendingValidatorDeposits].MinusRef()
	b.sharedFieldReferences[types.PendingValidatorDeposits] = stateutil.NewRef(1)
	b.pendingValidatorDeposits = deposits
	b.markFieldAsDirty(types.PendingValidatorDeposits)
	return nil
}
