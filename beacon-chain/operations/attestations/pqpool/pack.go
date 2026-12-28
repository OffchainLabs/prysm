package pqpool

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/altair"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	orbittel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/orbit"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/sirupsen/logrus"
)

type group struct {
	data          *ethpb.AttestationData
	participation []byte
	flags         []uint8
	signatures    map[primitives.CommitteeIndex]map[primitives.ValidatorIndex][]byte
	eligibleCore  uint64
	eligibleOrbit uint64
	cut           bool
}

// The state is the parent state advanced to the proposal slot.
func Pack(ctx context.Context, st state.ReadOnlyBeaconState, singles []*ethpb.SingleAttestationPQ) ([]ethpb.Att, error) {
	start := time.Now()
	cfg := params.BeaconConfig()
	slot := st.Slot()
	currentEpoch := slots.ToEpoch(slot)
	previousEpoch := currentEpoch
	if currentEpoch > 0 {
		previousEpoch = currentEpoch - 1
	}
	currentParticipation, err := st.CurrentEpochParticipation()
	if err != nil {
		return nil, err
	}
	previousParticipation, err := st.PreviousEpochParticipation()
	if err != nil {
		return nil, err
	}

	groups := make(map[[32]byte]*group)
	for _, single := range singles {
		data := single.Data
		if data.Slot+cfg.MinAttestationInclusionDelayPQ > slot {
			continue
		}
		var participation []byte
		switch data.Target.Epoch {
		case currentEpoch:
			participation = currentParticipation
		case previousEpoch:
			participation = previousParticipation
		default:
			continue
		}
		root, err := data.HashTreeRoot()
		if err != nil {
			return nil, err
		}
		g, ok := groups[root]
		if !ok {
			g = &group{data: data, participation: participation, signatures: make(map[primitives.CommitteeIndex]map[primitives.ValidatorIndex][]byte)}
			groups[root] = g
			// A vote with a source the block import rejects yields an error here and its group stays without flags.
			flags, err := altair.AttestationParticipationFlagIndices(st, data, slot-data.Slot, st.LatestBlockHeader().Slot)
			if err == nil {
				for f, set := range flags {
					if set {
						g.flags = append(g.flags, f)
					}
				}
			}
		}
		if !g.sets(single.AttesterIndex) {
			continue
		}
		if g.signatures[single.CommitteeId] == nil {
			g.signatures[single.CommitteeId] = make(map[primitives.ValidatorIndex][]byte)
		}
		g.signatures[single.CommitteeId][single.AttesterIndex] = single.Signature
	}

	ordered := make([]*group, 0, len(groups))
	for _, g := range groups {
		if len(g.signatures) > 0 {
			ordered = append(ordered, g)
		}
	}
	// Newest first, they still earn the head reward.
	slices.SortFunc(ordered, func(a, b *group) int {
		if c := cmp.Compare(b.data.Slot, a.data.Slot); c != 0 {
			return c
		}
		return slices.Compare(a.data.BeaconBlockRoot, b.data.BeaconBlockRoot)
	})

	budget := cfg.MaxAttestationSignaturesPerBlock
	orbitBudget := cfg.MaxOrbitAttestationSignaturesPerBlock
	var atts []ethpb.Att
	var counts orbittel.PackCounts
	for _, g := range ordered {
		if uint64(len(atts)) >= cfg.MaxAttestationsPQ || budget == 0 {
			counts.Examined = true
			break
		}
		att, orbitVotes, err := g.attestation(ctx, st, budget, orbitBudget)
		if err != nil {
			return nil, err
		}
		counts.Examined = counts.Examined || g.cut
		if att == nil {
			counts.EligibleCore += g.eligibleCore
			counts.EligibleOrbit += g.eligibleOrbit
			continue
		}
		if err := blocks.VerifyAttestationNoVerifySignature(ctx, st, att); err != nil {
			log.WithError(err).WithField("slot", g.data.Slot).Debug("Skipping attestation that does not fit the block")
			continue
		}
		counts.EligibleCore += g.eligibleCore
		counts.EligibleOrbit += g.eligibleOrbit
		budget -= att.AggregationBits.Count()
		orbitBudget -= orbitVotes
		atts = append(atts, att)
	}

	counts.Selected = cfg.MaxAttestationSignaturesPerBlock - budget
	counts.SelectedOrbit = cfg.MaxOrbitAttestationSignaturesPerBlock - orbitBudget
	orbittel.PackingFrom(ctx).Counted(counts)
	packDuration.Observe(time.Since(start).Seconds())
	log.WithFields(logrus.Fields{
		"slot":         slot,
		"attestations": len(atts),
		"signatures":   cfg.MaxAttestationSignaturesPerBlock - budget,
		"orbit":        cfg.MaxOrbitAttestationSignaturesPerBlock - orbitBudget,
		"pooled":       len(singles),
	}).Info("Packed PQ attestations")
	return atts, nil
}

func (g *group) sets(index primitives.ValidatorIndex) bool {
	if uint64(index) >= uint64(len(g.participation)) {
		return false
	}
	for _, f := range g.flags {
		if g.participation[index]>>f&1 == 0 {
			return true
		}
	}
	return false
}

// Takes at most budget votes in committee and position order, so a backlog still fills the block.
// Spec: compute_attestation_groups_for_block caps orbit votes so the rest of a backlog is left to the core.
func (g *group) attestation(ctx context.Context, st state.ReadOnlyBeaconState, budget, orbitBudget uint64) (*ethpb.AttestationPQ, uint64, error) {
	set, err := st.AttestingSet(g.data.Target.Epoch)
	if err != nil {
		return nil, 0, err
	}
	orbitVotes := uint64(0)
	committeeIndices := make([]primitives.CommitteeIndex, 0, len(g.signatures))
	for ci := range g.signatures {
		committeeIndices = append(committeeIndices, ci)
	}
	slices.Sort(committeeIndices)

	activeCount, err := helpers.ActiveValidatorCount(ctx, st, g.data.Target.Epoch)
	if err != nil {
		return nil, 0, err
	}
	committeeCount := helpers.SlotCommitteeCount(activeCount)

	committeeBits := ethpb.NewCommitteeBitsPQ()
	var positions []uint64
	var voters []primitives.ValidatorIndex
	signatures := make(map[primitives.ValidatorIndex][]byte)
	total := uint64(0)
	for _, ci := range committeeIndices {
		if uint64(len(positions)) == budget {
			g.cut = true
			break
		}
		if uint64(ci) >= committeeCount {
			break
		}
		committee, err := helpers.BeaconCommitteeFromState(ctx, st, g.data.Slot, ci)
		if err != nil {
			continue
		}
		taken := false
		for i, index := range committee {
			if uint64(len(positions)) == budget {
				g.cut = true
				break
			}
			sig, ok := g.signatures[ci][index]
			if !ok {
				continue
			}
			if _, inOrbit := slices.BinarySearch(set.Orbit, index); inOrbit {
				g.eligibleOrbit++
				if orbitVotes == orbitBudget {
					continue
				}
				orbitVotes++
			} else {
				g.eligibleCore++
			}
			positions = append(positions, total+uint64(i))
			voters = append(voters, index)
			signatures[index] = sig
			taken = true
		}
		if taken {
			committeeBits.SetBitAt(uint64(ci), true)
			total += uint64(len(committee))
		}
	}
	if len(positions) == 0 {
		return nil, 0, nil
	}
	bits := bitfield.NewBitlist(total)
	for _, p := range positions {
		bits.SetBitAt(p, true)
	}
	// Spec: signatures follow validator index order.
	slices.Sort(voters)
	sigs := make([][]byte, len(voters))
	for i, index := range voters {
		sigs[i] = signatures[index]
	}
	return &ethpb.AttestationPQ{AggregationBits: bits, Data: g.data, CommitteeBits: committeeBits, Signatures: sigs}, orbitVotes, nil
}
