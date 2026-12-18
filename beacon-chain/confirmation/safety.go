package confirmation

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// GetAdversarialWeight returns the maximum adversarial weight that can support
// a competing block against blockRoot. When the block crosses an epoch boundary
// from its parent, the adversarial range starts at the block's epoch start
// instead of the block's slot.
//
//	<spec fn="get_adversarial_weight" fork="phase0">
//
//	current_slot = get_current_slot(store)
//	block = store.blocks[block_root]
//	if get_block_epoch(store, block_root) > get_block_epoch(store, block.parent_root):
//	    start_slot = compute_start_slot_at_epoch(get_block_epoch(store, block_root))
//	    return compute_adversarial_weight(store, balance_source, start_slot, current_slot - 1)
//	else:
//	    return compute_adversarial_weight(store, balance_source, block.slot, current_slot - 1)
//	</spec>
func GetAdversarialWeight(
	fc ForkchoiceReader,
	weigh CommitteeWeigher,
	blockRoot [32]byte,
	currentSlot primitives.Slot,
	equivScorer EquivocationScorer,
) (uint64, error) {
	blockSlot, err := fc.Slot(blockRoot)
	if err != nil {
		return 0, err
	}
	parentRoot, err := fc.ParentRoot(blockRoot)
	if err != nil {
		return 0, err
	}
	parentSlot, err := fc.Slot(parentRoot)
	if err != nil {
		return 0, err
	}

	if currentSlot == 0 {
		return 0, nil
	}

	var startSlot primitives.Slot
	blockEpoch := slots.ToEpoch(blockSlot)
	parentEpoch := slots.ToEpoch(parentSlot)
	if blockEpoch > parentEpoch {
		startSlot = slots.UnsafeEpochStart(blockEpoch)
	} else {
		startSlot = blockSlot
	}

	equivScore := equivScorer(startSlot, currentSlot-1)
	return ComputeAdversarialWeight(weigh, equivScore, startSlot, currentSlot-1), nil
}

// ComputeEmptySlotSupportDiscount returns the weight that can be discounted from
// the safety threshold when there are empty (skipped) slots between the block's
// parent and the block itself. Validators in those empty slots who already voted
// for the parent can't be used by an attacker.
//
//	<spec fn="compute_empty_slot_support_discount" fork="phase0">
//
//	block = store.blocks[block_root]
//	parent_block = store.blocks[block.parent_root]
//	if parent_block.slot + 1 == block.slot:
//	    return Gwei(0)
//	parent_block_node = get_node_for_root(block.parent_root)
//	parent_support_in_empty_slots = get_node_support_between_slots(
//	    store, balance_source, {parent_block_node},
//	    parent_block.slot + 1, block.slot - 1)
//	adversarial_weight = compute_adversarial_weight(
//	    store, balance_source, parent_block.slot + 1, block.slot - 1)
//	if parent_support_in_empty_slots > adversarial_weight:
//	    return parent_support_in_empty_slots - adversarial_weight
//	else:
//	    return Gwei(0)
//	</spec>
//
// Gloas counts the pending node of the parent together with the full or empty parent node the block builds on.
//
//	<spec fn="compute_empty_slot_support_discount" fork="gloas">
//
//	parent_node = get_ancestor(store, get_node_for_root(block_root), parent_block.slot)
//	parent_pending_node = get_node_for_root(block.parent_root)
//	parent_support_in_empty_slots = get_node_support_between_slots(
//	    store, balance_source, {parent_pending_node, parent_node},
//	    parent_block.slot + 1, block.slot - 1)
//	</spec>
func ComputeEmptySlotSupportDiscount(
	fc ForkchoiceReader,
	support *SupportMap,
	totalActiveBalance uint64,
	blockRoot [32]byte,
	equivScorer EquivocationScorer,
) uint64 {
	// A zero discount on error raises the threshold, so these error returns fail closed.
	blockSlot, err := fc.Slot(blockRoot)
	if err != nil {
		return 0
	}
	parentRoot, err := fc.ParentRoot(blockRoot)
	if err != nil {
		return 0
	}
	parentSlot, err := fc.Slot(parentRoot)
	if err != nil {
		return 0
	}

	// No empty slot between parent and block.
	if parentSlot+1 == blockSlot {
		return 0
	}

	emptyStart := parentSlot + 1
	emptyEnd := blockSlot - 1

	parentBlockHash, err := fc.BlockHash(parentRoot)
	if err != nil {
		log.WithError(err).WithField("parentRoot", bytesutil.ShortRoot(parentRoot[:])).Debug("Could not get parent block hash for empty slot support discount")
		return 0
	}
	parentFull := fc.ParentHash(blockRoot) == parentBlockHash
	parentSupport := support.NodeSupportBetweenSlots(parentRoot, parentSlot, parentFull, emptyStart, emptyEnd)
	equivScore := equivScorer(emptyStart, emptyEnd)
	adversarial := ComputeAdversarialWeight(support.CommitteeWeigher(totalActiveBalance), equivScore, emptyStart, emptyEnd)

	if parentSupport > adversarial {
		return parentSupport - adversarial
	}
	return 0
}

// ComputeSafetyThreshold computes the LMD-GHOST safety threshold for a block.
// A block is confirmed when its attestation score exceeds this threshold.
//
//	<spec fn="compute_safety_threshold" fork="phase0">
//
//	proposer_score = compute_proposer_score(balance_source)
//	maximum_support = compute_committee_weight_between_slots(
//	    store, balance_source, parent_block.slot + 1, current_slot - 1)
//	support_discount = get_support_discount(store, balance_source, block_root)
//	adversarial_weight = get_adversarial_weight(store, balance_source, block_root)
//	assert support_discount <= maximum_support
//	return (maximum_support + proposer_score + 2 * adversarial_weight - support_discount) // 2
//	</spec>
func ComputeSafetyThreshold(
	fc ForkchoiceReader,
	support *SupportMap,
	totalActiveBalance uint64,
	blockRoot [32]byte,
	currentSlot primitives.Slot,
	equivScorer EquivocationScorer,
) (uint64, error) {
	if currentSlot == 0 {
		return 0, nil
	}
	parentRoot, err := fc.ParentRoot(blockRoot)
	if err != nil {
		return 0, err
	}
	parentSlot, err := fc.Slot(parentRoot)
	if err != nil {
		return 0, err
	}

	weigh := support.CommitteeWeigher(totalActiveBalance)
	proposerScore := ComputeProposerScore(totalActiveBalance)
	maximumSupport := weigh(parentSlot+1, currentSlot-1)
	supportDiscount := ComputeEmptySlotSupportDiscount(fc, support, totalActiveBalance, blockRoot, equivScorer)
	adversarialWeight, err := GetAdversarialWeight(fc, weigh, blockRoot, currentSlot, equivScorer)
	if err != nil {
		return 0, err
	}

	if supportDiscount > maximumSupport {
		return 0, fmt.Errorf("support discount %d exceeds maximum support %d", supportDiscount, maximumSupport)
	}
	return (maximumSupport + proposerScore + 2*adversarialWeight - supportDiscount) / 2, nil
}

// IsOneConfirmed returns true if the block is LMD-GHOST safe: its attestation
// score exceeds the safety threshold. Optimistic blocks are never confirmed.
//
//	<spec fn="is_one_confirmed" fork="phase0">
//
//	support = get_attestation_score(store, block_root, balance_source)
//	safety_threshold = compute_safety_threshold(store, block_root, balance_source)
//	return support > safety_threshold
//	</spec>
func IsOneConfirmed(
	fc ForkchoiceReader,
	support *SupportMap,
	totalActiveBalance uint64,
	blockRoot [32]byte,
	currentSlot primitives.Slot,
	equivScorer EquivocationScorer,
) bool {
	// Don't confirm optimistic blocks (per PR discussion, not in spec).
	optimistic, err := fc.IsOptimistic(blockRoot)
	if err != nil || optimistic {
		return false
	}

	score := support.AttestationScore(blockRoot)
	threshold, err := ComputeSafetyThreshold(fc, support, totalActiveBalance, blockRoot, currentSlot, equivScorer)
	if err != nil {
		return false
	}
	return score > threshold
}
