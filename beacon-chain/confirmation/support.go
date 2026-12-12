package confirmation

import (
	"context"
	"fmt"

	forkchoicetypes "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// noAssignment marks a validator with no attestation duty in an epoch.
const noAssignment = uint8(0xFF)

// epochSlotTable maps every validator to its assigned attestation slot within one
// epoch. This makes membership queries O(1).
type epochSlotTable struct {
	start      primitives.Slot
	seed       [32]byte // attester shuffling seed
	slotOffset []uint8  // val index -> slot offset
}

// newEpochSlotTable builds the table for one epoch
func newEpochSlotTable(ctx context.Context, committees CommitteeAccessor, epoch primitives.Epoch, seed [32]byte, sizeHint int) (*epochSlotTable, error) {
	start, err := slots.EpochStart(epoch)
	if err != nil {
		return nil, fmt.Errorf("failed to get epoch start: %w", err)
	}

	offs := make([]uint8, sizeHint)
	for i := range offs {
		offs[i] = noAssignment
	}

	spe := primitives.Slot(params.BeaconConfig().SlotsPerEpoch)
	for slot := start; slot < start+spe; slot++ {
		members, err := committees.Committee(ctx, slot)
		if err != nil {
			return nil, fmt.Errorf("failed to get committee for slot %d: %w", slot, err)
		}

		for _, v := range members {
			if uint64(v) >= uint64(len(offs)) {
				grown := make([]uint8, v+1)
				copy(grown, offs)
				for i := len(offs); i < len(grown); i++ {
					grown[i] = noAssignment
				}
				offs = grown
			}

			offs[v] = uint8(slot - start)
		}
	}
	return &epochSlotTable{start: start, seed: seed, slotOffset: offs}, nil
}

// assignedSlot computes the attestation slot assigned to a validator in this epoch, if any.
// Caller should check the boolean return value before using the slot.
func (t *epochSlotTable) assignedSlot(v primitives.ValidatorIndex) (primitives.Slot, bool) {
	if uint64(v) >= uint64(len(t.slotOffset)) {
		return 0, false
	}

	if t.slotOffset[v] == noAssignment {
		return 0, false
	}

	return t.start + primitives.Slot(t.slotOffset[v]), true
}

// committeeWeights holds the committee weight of one balance source per slot.
// The tables cover consecutive epochs in ascending order, as rebuildTables builds them.
type committeeWeights struct {
	start primitives.Slot // start slot of the first epoch
	slot  [][]uint64      // [epoch][offset]
	pair  [][]uint64      // [epoch][offset*spe + offset in the next epoch], for validators in both
}

// newCommitteeWeights takes the active validators from balances and slashedBalances.
func newCommitteeWeights(
	balances []uint64,
	slashedBalances map[primitives.ValidatorIndex]uint64,
	tables []*epochSlotTable,
) *committeeWeights {
	spe := int(params.BeaconConfig().SlotsPerEpoch)
	w := &committeeWeights{
		slot: make([][]uint64, len(tables)),
		pair: make([][]uint64, max(len(tables)-1, 0)),
	}
	if len(tables) > 0 {
		w.start = tables[0].start
	}
	for i := range w.slot {
		w.slot[i] = make([]uint64, spe)
	}
	for i := range w.pair {
		w.pair[i] = make([]uint64, spe*spe)
	}

	offs := make([]uint8, len(tables))
	for i, bal := range balances {
		if bal != 0 {
			w.add(tables, offs, primitives.ValidatorIndex(i), bal)
		}
	}
	for idx, bal := range slashedBalances {
		w.add(tables, offs, idx, bal)
	}
	return w
}

func (w *committeeWeights) add(tables []*epochSlotTable, offs []uint8, v primitives.ValidatorIndex, bal uint64) {
	for i, t := range tables {
		offs[i] = noAssignment
		if uint64(v) < uint64(len(t.slotOffset)) {
			offs[i] = t.slotOffset[v]
		}
		if offs[i] != noAssignment {
			w.slot[i][offs[i]] += bal
		}
	}

	spe := int(params.BeaconConfig().SlotsPerEpoch)
	for i, pair := range w.pair {
		if offs[i] != noAssignment && offs[i+1] != noAssignment {
			pair[int(offs[i])*spe+int(offs[i+1])] += bal
		}
	}
}

// weigher returns compute_committee_weight_between_slots for this balance source.
//
//	<spec fn="compute_committee_weight_between_slots" fork="phase0">
//
//	if start_slot > end_slot:
//	    return Gwei(0)
//	if is_full_validator_set_covered(start_slot, end_slot):
//	    return get_total_active_balance(balance_source)
//	participants: set[ValidatorIndex] = set()
//	for slot in range(start_slot, end_slot + 1):
//	    participants.update(get_slot_committee(store, Slot(slot)))
//	active_participants: set[ValidatorIndex] = set()
//	current_epoch = get_current_epoch(balance_source)
//	for index in participants:
//	    if is_active_validator(balance_source.validators[index], current_epoch):
//	        active_participants.add(index)
//	return get_total_balance(balance_source, active_participants)
//	</spec>
func (w *committeeWeights) weigher(totalActiveBalance uint64) CommitteeWeigher {
	return func(startSlot, endSlot primitives.Slot) uint64 {
		if startSlot > endSlot {
			return 0
		}
		if IsFullValidatorSetCovered(startSlot, endSlot) {
			return totalActiveBalance
		}

		spe := primitives.Slot(params.BeaconConfig().SlotsPerEpoch)
		offsetRange := func(i int) (primitives.Slot, primitives.Slot, bool) {
			start := w.start + primitives.Slot(i)*spe
			if endSlot < start || startSlot >= start+spe {
				return 0, 0, false
			}

			lo, hi := primitives.Slot(0), spe-1
			if startSlot > start {
				lo = startSlot - start
			}
			if endSlot < start+spe-1 {
				hi = endSlot - start
			}
			return lo, hi, true
		}

		total := uint64(0)
		for i := range w.slot {
			lo, hi, ok := offsetRange(i)
			if !ok {
				continue
			}
			for o := lo; o <= hi; o++ {
				total += w.slot[i][o]
			}
		}

		// A validator in range in two adjacent epochs was summed twice.
		for i, pair := range w.pair {
			loI, hiI, okI := offsetRange(i)
			loJ, hiJ, okJ := offsetRange(i + 1)
			if !okI || !okJ {
				continue
			}
			for a := loI; a <= hiI; a++ {
				for b := loJ; b <= hiJ; b++ {
					total -= pair[a*spe+b]
				}
			}
		}

		return max(total, params.BeaconConfig().EffectiveBalanceIncrement)
	}
}

// SupportMap pre-aggregates vote support for the slot-range queries FCR needs.
// totalSupport backs get_attestation_score (a vote credits every ancestor);
type SupportMap struct {
	votes           []forkchoicetypes.VoteData
	balances        []uint64
	slashedBalances map[primitives.ValidatorIndex]uint64
	equivocating    map[primitives.ValidatorIndex]bool
	tables          []*epochSlotTable
	weights         *committeeWeights
	rootWeights     map[[32]byte]uint64
	totalSupport    map[[32]byte]uint64
}

func NewSupportMap() *SupportMap {
	return &SupportMap{
		weights:      newCommitteeWeights(nil, nil, nil),
		rootWeights:  make(map[[32]byte]uint64),
		totalSupport: make(map[[32]byte]uint64),
	}
}

// Build snapshots the query inputs and aggregates per-root vote weights, it reads no forkchoice state so it can run off the lock.
func (s *SupportMap) Build(
	votes []forkchoicetypes.VoteData,
	balances []uint64,
	slashedBalances map[primitives.ValidatorIndex]uint64,
	tables []*epochSlotTable,
	equivocating map[primitives.ValidatorIndex]bool,
) {
	s.votes = votes
	s.balances = balances
	s.slashedBalances = slashedBalances
	s.tables = tables
	s.equivocating = equivocating
	s.weights = newCommitteeWeights(balances, slashedBalances, tables)

	hasEquivocating := len(equivocating) > 0

	clear(s.rootWeights)
	for i, vote := range votes {
		if vote.Root == ([32]byte{}) {
			continue
		}
		if i >= len(balances) || balances[i] == 0 {
			continue
		}
		if hasEquivocating && equivocating[primitives.ValidatorIndex(i)] {
			continue
		}
		s.rootWeights[vote.Root] += balances[i]
	}
}

func (s *SupportMap) Accumulate(fc ForkchoiceReader) {
	clear(s.totalSupport)
	for root, bal := range s.rootWeights {
		r := root
		for {
			s.totalSupport[r] += bal
			parent, err := fc.ParentRoot(r)
			if err != nil || parent == ([32]byte{}) {
				break
			}
			r = parent
		}
	}
}

// NodeSupportBetweenSlots implements get_node_support_between_slots.
// The spec sums over a participant set union, so a validator sitting in committees
// of several slots in the range counts once.
// From Gloas, the nodes are the pending node of the block and its full or empty node.
//
//	<spec fn="get_node_support_between_slots" fork="phase0">
//
//	participants = set()
//	for slot in range(start_slot, end_slot + 1):
//	    participants.update(get_slot_committee(store, slot))
//	return sum(balance[i] for i in participants
//	    if get_supported_node(store, latest_messages[i]) in nodes
//	    and i not in equivocating_indices)
//	</spec>
func (s *SupportMap) NodeSupportBetweenSlots(root [32]byte, rootSlot primitives.Slot, full bool, startSlot, endSlot primitives.Slot) uint64 {
	if root == ([32]byte{}) {
		return 0
	}
	gloas := slots.ToEpoch(rootSlot) >= params.BeaconConfig().GloasForkEpoch
	hasEquivocating := len(s.equivocating) > 0
	total := uint64(0)
	for i, vote := range s.votes {
		if vote.Root != root {
			continue
		}
		// Gloas votes cast in the block's slot support the pending node, later votes support the full or empty node.
		if gloas && vote.Slot > rootSlot && vote.PayloadStatus != full {
			continue
		}
		if i >= len(s.balances) || s.balances[i] == 0 {
			continue
		}
		if hasEquivocating && s.equivocating[primitives.ValidatorIndex(i)] {
			continue
		}
		for _, t := range s.tables {
			if sl, ok := t.assignedSlot(primitives.ValidatorIndex(i)); ok && sl >= startSlot && sl <= endSlot {
				total += s.balances[i]
				break
			}
		}
	}
	return total
}

// AttestationScore implements get_attestation_score, votes for descendants count as support.
//
//	<spec fn="get_attestation_score" fork="phase0">
//
//	return sum(balance[i] for i in active_unslashed
//	    if i in latest_messages and i not in equivocating_indices
//	    and get_ancestor(store, latest_messages[i].root, store.blocks[root].slot) == root)
//	</spec>
func (s *SupportMap) AttestationScore(root [32]byte) uint64 {
	return s.totalSupport[root]
}

// EquivocationScore implements the spec's get_equivocation_score.
func (s *SupportMap) EquivocationScore(startSlot, endSlot primitives.Slot) uint64 {
	return equivocationScore(s.balances, s.slashedBalances, s.tables, s.equivocating, startSlot, endSlot)
}

// equivocationScore implements get_equivocation_score with balances and slashedBalances as the balance source.
func equivocationScore(
	balances []uint64,
	slashedBalances map[primitives.ValidatorIndex]uint64,
	tables []*epochSlotTable,
	equivocating map[primitives.ValidatorIndex]bool,
	startSlot, endSlot primitives.Slot,
) uint64 {
	total := uint64(0)
	for idx, isEquivocating := range equivocating {
		if !isEquivocating || uint64(idx) >= uint64(len(balances)) {
			continue
		}
		bal := balances[idx] + slashedBalances[idx]
		if bal == 0 {
			continue
		}
		for _, t := range tables {
			if sl, ok := t.assignedSlot(idx); ok && sl >= startSlot && sl <= endSlot {
				total += bal
				break
			}
		}
	}
	return total
}

// CommitteeWeigher returns compute_committee_weight_between_slots for this balance source.
func (s *SupportMap) CommitteeWeigher(totalActiveBalance uint64) CommitteeWeigher {
	return s.weights.weigher(totalActiveBalance)
}
