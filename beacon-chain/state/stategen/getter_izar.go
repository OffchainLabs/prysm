package stategen

import (
	"context"

	coretime "github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: get_fork_choice_indices
func coreBalances(ctx context.Context, st state.ReadOnlyBeaconState, epoch primitives.Epoch) ([]uint64, error) {
	// A state holds the attesting sets up to the epoch after its own, and none before the fork.
	if st.Version() < version.Izar || coretime.CurrentEpoch(st)+1 < epoch {
		start, err := slots.EpochStart(epoch)
		if err != nil {
			return nil, err
		}
		st, err = ReplayProcessSlots(ctx, st.Copy(), start)
		if err != nil {
			return nil, errors.Wrap(err, "could not advance the state to the checkpoint epoch")
		}
	}
	set, err := st.AttestingSet(epoch)
	if err != nil {
		return nil, err
	}
	balances := make([]uint64, st.NumValidators())
	for _, idx := range set.Core {
		val, err := st.ValidatorAtIndexReadOnly(idx)
		if err != nil {
			return nil, err
		}
		if !val.Slashed() {
			balances[idx] = val.EffectiveBalance()
		}
	}
	return balances, nil
}
