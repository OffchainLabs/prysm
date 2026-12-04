package confirmation

import (
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// IsFullValidatorSetCovered returns true if the slot range [startSlot, endSlot]
// includes an entire epoch of committee assignments.
//
//	<spec fn="is_full_validator_set_covered" fork="phase0">
//
//	start_full_epoch = compute_epoch_at_slot(start_slot + (SLOTS_PER_EPOCH - 1))
//	end_full_epoch = compute_epoch_at_slot(Slot(end_slot + 1))
//	return start_full_epoch < end_full_epoch
//	</spec>
func IsFullValidatorSetCovered(startSlot, endSlot primitives.Slot) bool {
	spe := params.BeaconConfig().SlotsPerEpoch
	startFullEpoch := slots.ToEpoch(startSlot + primitives.Slot(spe-1))
	endFullEpoch := slots.ToEpoch(endSlot + 1)
	return startFullEpoch < endFullEpoch
}

// ComputeAdversarialWeight returns the maximum possible adversarial weight in
// committees for [startSlot, endSlot], discounting known equivocators.
//
//	<spec fn="compute_adversarial_weight" fork="phase0">
//
//	maximum_weight = compute_committee_weight_between_slots(
//	    store, balance_source, start_slot, end_slot)
//	max_adversarial_weight = maximum_weight // 100 * CONFIRMATION_BYZANTINE_THRESHOLD
//	equivocation_score = get_equivocation_score(store, balance_source, start_slot, end_slot)
//	if max_adversarial_weight > equivocation_score:
//	    return max_adversarial_weight - equivocation_score
//	else:
//	    return Gwei(0)
//	</spec>
func ComputeAdversarialWeight(weigh CommitteeWeigher, equivocationScore uint64, startSlot, endSlot primitives.Slot) uint64 {
	maximumWeight := weigh(startSlot, endSlot)
	maxAdversarialWeight := maximumWeight / 100 * params.BeaconConfig().ConfirmationByzantineThreshold
	if maxAdversarialWeight > equivocationScore {
		return maxAdversarialWeight - equivocationScore
	}
	return 0
}

// ComputeProposerScore returns the proposer boost score based on total active balance.
//
//	<spec fn="compute_proposer_score" fork="phase0">
//
//	committee_weight = get_total_active_balance(state) // SLOTS_PER_EPOCH
//	return (committee_weight * PROPOSER_SCORE_BOOST) // 100
//	</spec>
func ComputeProposerScore(totalActiveBalance uint64) uint64 {
	committeeWeight := totalActiveBalance / uint64(params.BeaconConfig().SlotsPerEpoch)
	return committeeWeight * params.BeaconConfig().ProposerScoreBoost / 100
}
