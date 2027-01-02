package izarpool

import (
	"cmp"
	"context"
	"slices"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/altair"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

type dataKey struct {
	slot        primitives.Slot
	index       primitives.CommitteeIndex
	head        [32]byte
	sourceEpoch primitives.Epoch
	sourceRoot  [32]byte
	targetEpoch primitives.Epoch
	targetRoot  [32]byte
}

type group struct {
	data          *ethpb.AttestationData
	flags         []uint8
	participation []byte
	orbit         []primitives.ValidatorIndex
	committees    map[primitives.CommitteeIndex]map[primitives.ValidatorIndex]int
	sizes         map[primitives.CommitteeIndex]int
	singles       map[primitives.ValidatorIndex]*ethpb.SingleAttestationIzar
}

type packer struct {
	st             state.ReadOnlyBeaconState
	current        primitives.Epoch
	previous       primitives.Epoch
	participation  map[primitives.Epoch][]byte
	committeeCount map[primitives.Epoch]uint64
	orbit          map[primitives.Epoch][]primitives.ValidatorIndex
}

// Pooled votes were verified on arrival, and the spec lets a node skip a second check of the same signature bytes.
// Spec: compute_block_attestations
func BlockAttestations(ctx context.Context, st state.ReadOnlyBeaconState, singles []*ethpb.SingleAttestationIzar) ([]ethpb.Att, error) {
	cfg := params.BeaconConfig()
	p := &packer{
		st:             st,
		current:        slots.ToEpoch(st.Slot()),
		participation:  make(map[primitives.Epoch][]byte, 2),
		committeeCount: make(map[primitives.Epoch]uint64, 2),
		orbit:          make(map[primitives.Epoch][]primitives.ValidatorIndex, 2),
	}
	p.previous = p.current
	if p.current > 0 {
		p.previous = p.current - 1
	}
	var err error
	if p.participation[p.current], err = st.CurrentEpochParticipation(); err != nil {
		return nil, err
	}
	if p.current != p.previous {
		if p.participation[p.previous], err = st.PreviousEpochParticipation(); err != nil {
			return nil, err
		}
	}

	// The head flag needs the minimum inclusion delay, so the newest votes go first.
	singles = slices.Clone(singles)
	slices.SortStableFunc(singles, func(a, b *ethpb.SingleAttestationIzar) int {
		return cmp.Compare(b.Data.Slot, a.Data.Slot)
	})

	// Spec: group_single_attestations
	groups := make(map[dataKey]*group)
	var ordered []*group
	var signatures, orbitSignatures uint64
	for _, single := range singles {
		if signatures == cfg.MaxAttestationSignaturesPerBlock {
			break
		}
		key := keyOf(single.Data)
		g, ok := groups[key]
		if !ok {
			if g, err = p.newGroup(ctx, single.Data); err != nil {
				return nil, err
			}
			groups[key] = g
		}
		if g == nil {
			continue
		}
		included, err := p.includable(ctx, g, single)
		if err != nil {
			return nil, err
		}
		if !included {
			continue
		}
		_, isOrbit := slices.BinarySearch(g.orbit, single.AttesterIndex)
		if isOrbit && orbitSignatures == cfg.MaxOrbitAttestationSignaturesPerBlock {
			continue
		}
		if len(g.singles) == 0 {
			if uint64(len(ordered)) == cfg.MaxAttestationsIzar {
				continue
			}
			ordered = append(ordered, g)
		}
		g.singles[single.AttesterIndex] = single
		signatures++
		if isOrbit {
			orbitSignatures++
		}
	}

	atts := make([]ethpb.Att, len(ordered))
	for i, g := range ordered {
		atts[i] = g.attestation()
	}
	return atts, nil
}

func keyOf(data *ethpb.AttestationData) dataKey {
	return dataKey{
		slot:        data.Slot,
		index:       data.CommitteeIndex,
		head:        bytesutil.ToBytes32(data.BeaconBlockRoot),
		sourceEpoch: data.Source.Epoch,
		sourceRoot:  bytesutil.ToBytes32(data.Source.Root),
		targetEpoch: data.Target.Epoch,
		targetRoot:  bytesutil.ToBytes32(data.Target.Root),
	}
}

// A nil group marks data that no block on this state can include.
// Spec: is_valid_single_attestation_for_block, the conditions on the data.
func (p *packer) newGroup(ctx context.Context, data *ethpb.AttestationData) (*group, error) {
	epoch := data.Target.Epoch
	if epoch != p.current && epoch != p.previous {
		return nil, nil
	}
	if epoch != slots.ToEpoch(data.Slot) {
		return nil, nil
	}
	slot := p.st.Slot()
	if data.Slot+params.BeaconConfig().MinAttestationInclusionDelay > slot {
		return nil, nil
	}
	if data.CommitteeIndex >= 2 {
		return nil, nil
	}
	// A source the state did not justify or a same slot vote for a full payload is an error here.
	flags, err := altair.AttestationParticipationFlagIndices(p.st, data, slot-data.Slot, p.st.LatestBlockHeader().Slot)
	if err != nil {
		return nil, nil
	}
	g := &group{
		data:          data,
		participation: p.participation[epoch],
		committees:    make(map[primitives.CommitteeIndex]map[primitives.ValidatorIndex]int),
		sizes:         make(map[primitives.CommitteeIndex]int),
		singles:       make(map[primitives.ValidatorIndex]*ethpb.SingleAttestationIzar),
	}
	for flag, set := range flags {
		if set {
			g.flags = append(g.flags, flag)
		}
	}
	if len(g.flags) == 0 {
		return nil, nil
	}
	if _, ok := p.committeeCount[epoch]; !ok {
		active, err := helpers.ActiveValidatorCount(ctx, p.st, epoch)
		if err != nil {
			return nil, err
		}
		p.committeeCount[epoch] = helpers.SlotCommitteeCount(active)
		set, err := p.st.AttestingSet(epoch)
		if err != nil {
			return nil, err
		}
		p.orbit[epoch] = set.Orbit
	}
	g.orbit = p.orbit[epoch]
	return g, nil
}

// Spec: is_valid_single_attestation_for_block, the conditions on the attester.
func (p *packer) includable(ctx context.Context, g *group, single *ethpb.SingleAttestationIzar) (bool, error) {
	if _, ok := g.singles[single.AttesterIndex]; ok {
		return false, nil
	}
	if !g.setsFlag(single.AttesterIndex) {
		return false, nil
	}
	if uint64(single.CommitteeId) >= p.committeeCount[g.data.Target.Epoch] {
		return false, nil
	}
	positions, ok := g.committees[single.CommitteeId]
	if !ok {
		committee, err := helpers.BeaconCommitteeFromState(ctx, p.st, g.data.Slot, single.CommitteeId)
		if err != nil {
			return false, err
		}
		positions = make(map[primitives.ValidatorIndex]int, len(committee))
		for i, index := range committee {
			positions[index] = i
		}
		g.committees[single.CommitteeId] = positions
		g.sizes[single.CommitteeId] = len(committee)
	}
	_, ok = positions[single.AttesterIndex]
	return ok, nil
}

// A vote that sets no new participation flag earns nothing and would only spend the signature budget.
func (g *group) setsFlag(index primitives.ValidatorIndex) bool {
	if uint64(index) >= uint64(len(g.participation)) {
		return false
	}
	for _, flag := range g.flags {
		if g.participation[index]>>flag&1 == 0 {
			return true
		}
	}
	return false
}

// Spec: compute_attestation_from_group
func (g *group) attestation() *ethpb.AttestationIzar {
	committeeOf := make(map[primitives.CommitteeIndex][]primitives.ValidatorIndex)
	attesters := make([]primitives.ValidatorIndex, 0, len(g.singles))
	for index, single := range g.singles {
		committeeOf[single.CommitteeId] = append(committeeOf[single.CommitteeId], index)
		attesters = append(attesters, index)
	}
	committeeIndices := make([]primitives.CommitteeIndex, 0, len(committeeOf))
	total := 0
	for ci := range committeeOf {
		committeeIndices = append(committeeIndices, ci)
		total += g.sizes[ci]
	}
	slices.Sort(committeeIndices)

	committeeBits := primitives.NewAttestationCommitteeBits()
	aggregationBits := bitfield.NewBitlist(uint64(total))
	offset := 0
	for _, ci := range committeeIndices {
		committeeBits.SetBitAt(uint64(ci), true)
		for _, index := range committeeOf[ci] {
			aggregationBits.SetBitAt(uint64(offset+g.committees[ci][index]), true)
		}
		offset += g.sizes[ci]
	}

	slices.Sort(attesters)
	sigs := make([][]byte, len(attesters))
	for i, index := range attesters {
		sigs[i] = g.singles[index].Signature
	}
	return &ethpb.AttestationIzar{AggregationBits: aggregationBits, Data: g.data, Signatures: sigs, CommitteeBits: committeeBits}
}
