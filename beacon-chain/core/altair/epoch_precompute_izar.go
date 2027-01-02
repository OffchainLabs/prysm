package altair

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/epoch/precompute"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

// Spec: get_active_validator_indices
func setAttestingSetActivity(st state.ReadOnlyBeaconState, vals []precompute.Validator, bal *precompute.Balance, prevEpoch, currentEpoch primitives.Epoch) error {
	current, err := st.AttestingSet(currentEpoch)
	if err != nil {
		return err
	}
	previous, err := st.AttestingSet(prevEpoch)
	if err != nil {
		return err
	}
	for _, indices := range [][]primitives.ValidatorIndex{current.Core, current.Orbit, previous.Core, previous.Orbit} {
		for _, idx := range indices {
			if uint64(idx) >= uint64(len(vals)) {
				return fmt.Errorf("attesting set index %d out of range for %d validators", idx, len(vals))
			}
		}
	}
	for _, indices := range [][]primitives.ValidatorIndex{current.Core, current.Orbit} {
		for _, idx := range indices {
			vals[idx].IsActiveCurrentEpoch = true
			bal.ActiveCurrentEpoch += vals[idx].CurrentEpochEffectiveBalance
		}
	}
	for _, indices := range [][]primitives.ValidatorIndex{previous.Core, previous.Orbit} {
		for _, idx := range indices {
			vals[idx].IsActivePrevEpoch = true
			bal.ActivePrevEpoch += vals[idx].CurrentEpochEffectiveBalance
		}
	}
	return nil
}

// Spec: get_flag_index_deltas
func scaleOrbitDeltas(st state.ReadOnlyBeaconState, vals []precompute.Validator, deltas []AttDelta) error {
	set, err := st.AttestingSet(time.PrevEpoch(st))
	if err != nil {
		return err
	}
	count, size := set.OrbitCandidateCount, uint64(len(set.Orbit))
	for _, idx := range set.Orbit {
		if uint64(idx) >= uint64(len(deltas)) {
			return fmt.Errorf("orbit index %d out of range for %d validators", idx, len(deltas))
		}
		// A slashed validator pays the flag penalty every epoch whether or not it is in the orbit.
		if vals[idx].IsSlashed {
			continue
		}
		d := &deltas[idx]
		d.HeadReward = d.HeadReward * count / size
		d.SourceReward = d.SourceReward * count / size
		d.TargetReward = d.TargetReward * count / size
		d.SourcePenalty = d.SourcePenalty * count / size
		d.TargetPenalty = d.TargetPenalty * count / size
	}
	return nil
}
