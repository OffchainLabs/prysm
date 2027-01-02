package blockchain

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/confirmation"
	coreTime "github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	forkchoicetypes "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: get_slot_committee
func (a *fcrCommitteeAccessor) shufflingSource(ctx context.Context, headState state.ReadOnlyBeaconState, headRoot [32]byte, epoch primitives.Epoch) (state.ReadOnlyBeaconState, error) {
	// An Izar state holds the attesting sets from its previous epoch on, and none before the fork.
	holds := headState.Version() < version.Izar
	if epoch >= params.BeaconConfig().IzarForkEpoch {
		holds = headState.Version() >= version.Izar && epoch+1 >= coreTime.CurrentEpoch(headState)
	}
	if holds {
		return headState, nil
	}
	start, err := slots.EpochStart(epoch)
	if err != nil {
		return nil, err
	}
	a.s.cfg.ForkChoiceStore.RLock()
	root, err := a.s.cfg.ForkChoiceStore.AncestorRoot(ctx, headRoot, start)
	a.s.cfg.ForkChoiceStore.RUnlock()
	if err != nil {
		return nil, errors.Wrap(err, "could not get the head ancestor at the epoch start")
	}
	st, err := a.s.fcrCheckpointState(ctx, forkchoicetypes.Checkpoint{Epoch: epoch, Root: root})
	if err != nil {
		return nil, err
	}
	// Read once per slot of the epoch, the cache keeps the state from being rebuilt each time.
	if err := a.s.checkpointStateCache.AddCheckpointState(&ethpb.Checkpoint{Epoch: epoch, Root: root[:]}, st); err != nil {
		return nil, err
	}
	return st, nil
}

// Spec: get_checkpoint_state
func (s *Service) checkpointStateEpoch(epoch primitives.Epoch) primitives.Epoch {
	if fork := params.BeaconConfig().IzarForkEpoch; epoch < fork && slots.ToEpoch(s.CurrentSlot()) >= fork {
		return fork
	}
	return epoch
}

// Spec: get_fork_choice_indices
func extractCoreBalanceInfo(st state.ReadOnlyBeaconState) (*confirmation.FFGStateInfo, error) {
	set, err := st.AttestingSet(coreTime.CurrentEpoch(st))
	if err != nil {
		return nil, err
	}
	total := uint64(0)
	balances := make([]uint64, st.NumValidators())
	slashedBalances := make(map[primitives.ValidatorIndex]uint64)
	for _, idx := range set.Core {
		val, err := st.ValidatorAtIndexReadOnly(idx)
		if err != nil {
			return nil, err
		}
		total += val.EffectiveBalance()
		if val.Slashed() {
			slashedBalances[idx] = val.EffectiveBalance()
			continue
		}
		balances[idx] = val.EffectiveBalance()
	}
	// The core total keeps the whole epoch shortcut of the committee weight an upper bound of the sum the spec takes.
	return &confirmation.FFGStateInfo{
		TotalActiveBalance: max(total, params.BeaconConfig().EffectiveBalanceIncrement),
		Balances:           balances,
		SlashedBalances:    slashedBalances,
	}, nil
}
