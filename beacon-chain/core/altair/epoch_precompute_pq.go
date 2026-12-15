package altair

import (
	"fmt"
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/epoch/precompute"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// Spec: get_active_validator_indices, the active flags and totals follow the attesting set at PQ.
func setAttestingSetActivity(st state.ReadOnlyBeaconState, vals []precompute.Validator, bal *precompute.Balance, prevEpoch, currentEpoch primitives.Epoch) error {
	current, err := st.AttestingSet(currentEpoch)
	if err != nil {
		return err
	}
	previous, err := st.AttestingSet(prevEpoch)
	if err != nil {
		return err
	}
	for _, sets := range [][]primitives.ValidatorIndex{current.Core, current.Orbit, previous.Core, previous.Orbit} {
		for _, idx := range sets {
			if uint64(idx) >= uint64(len(vals)) {
				return fmt.Errorf("attesting set index %d out of range for %d validators", idx, len(vals))
			}
		}
	}
	for _, idx := range slices.Concat(current.Core, current.Orbit) {
		vals[idx].IsActiveCurrentEpoch = true
		bal.ActiveCurrentEpoch += vals[idx].CurrentEpochEffectiveBalance
	}
	for _, idx := range slices.Concat(previous.Core, previous.Orbit) {
		vals[idx].IsActivePrevEpoch = true
		bal.ActivePrevEpoch += vals[idx].CurrentEpochEffectiveBalance
	}
	for _, idx := range previous.Orbit {
		vals[idx].IsPrevEpochOrbit = true
	}
	bal.OrbitCandidateCount = previous.OrbitCandidateCount
	bal.OrbitSize = uint64(len(previous.Orbit))
	return nil
}

// Spec: get_flag_index_deltas, the orbit scaling at its end
func scaleOrbitDelta(bal *precompute.Balance, d *AttDelta) {
	d.HeadReward = d.HeadReward * bal.OrbitCandidateCount / bal.OrbitSize
	d.SourceReward = d.SourceReward * bal.OrbitCandidateCount / bal.OrbitSize
	d.TargetReward = d.TargetReward * bal.OrbitCandidateCount / bal.OrbitSize
	d.SourcePenalty = d.SourcePenalty * bal.OrbitCandidateCount / bal.OrbitSize
	d.TargetPenalty = d.TargetPenalty * bal.OrbitCandidateCount / bal.OrbitSize
}

// Spec: get_attester_base_reward
func attesterBaseReward(baseReward, index uint64, set *ethpb.AttestingSet) uint64 {
	if set == nil {
		return baseReward
	}
	if _, found := slices.BinarySearch(set.Orbit, primitives.ValidatorIndex(index)); !found {
		return baseReward
	}
	return baseReward * set.OrbitCandidateCount / uint64(len(set.Orbit))
}
