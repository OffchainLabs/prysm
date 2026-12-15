package stateutil

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

// Spec: get_total_core_balance and get_core_target_balance, current and previous are the cores of those epochs.
func UnrealizedCheckpointBalancesPQ(cp, pp []byte, validators ValReader, current, previous []primitives.ValidatorIndex) (uint64, uint64, uint64, error) {
	targetIdx := params.BeaconConfig().TimelyTargetFlagIndex
	var active, currentTarget, prevTarget uint64
	for _, idx := range current {
		if uint64(idx) >= uint64(validators.Len()) || uint64(idx) >= uint64(len(cp)) {
			return 0, 0, 0, fmt.Errorf("attesting set index %d out of range", idx)
		}
		v, err := validators.At(int(idx)) // lint:ignore uintcast -- bounded by the validator count above.
		if err != nil {
			return 0, 0, 0, err
		}
		active += v.EffectiveBalance
		if !v.Slashed && (cp[idx]>>targetIdx)&1 == 1 {
			currentTarget += v.EffectiveBalance
		}
	}
	for _, idx := range previous {
		if uint64(idx) >= uint64(validators.Len()) || uint64(idx) >= uint64(len(pp)) {
			return 0, 0, 0, fmt.Errorf("attesting set index %d out of range", idx)
		}
		v, err := validators.At(int(idx)) // lint:ignore uintcast -- bounded by the validator count above.
		if err != nil {
			return 0, 0, 0, err
		}
		if !v.Slashed && (pp[idx]>>targetIdx)&1 == 1 {
			prevTarget += v.EffectiveBalance
		}
	}
	active, prevTarget, currentTarget = ensureLowerBound(active, prevTarget, currentTarget)
	return active, prevTarget, currentTarget, nil
}
