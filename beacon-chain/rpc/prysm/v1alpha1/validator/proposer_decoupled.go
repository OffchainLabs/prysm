package validator

import (
	"errors"
	"fmt"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/decoupled"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/sirupsen/logrus"
)

// FG rows from the pool, AC votes and support bits from the store.
func (vs *Server) setDecoupledFields(sBlk interfaces.SignedBeaconBlock, head state.BeaconState) error {
	rows, err := vs.setDecoupledAttestations(sBlk, head)
	if err != nil {
		return fmt.Errorf("decoupled attestations: %w", err)
	}
	votes, voters, support, err := vs.setAvailableAttestations(sBlk, head)
	if err != nil {
		return fmt.Errorf("available attestations: %w", err)
	}
	log.WithFields(logrus.Fields{"slot": sBlk.Block().Slot(), "votes": votes, "voters": voters, "support": support, "finalityRows": rows}).Info("Built decoupled block")
	return nil
}

// First-acceptance order, each row must set a new bit in one working copy. Whole rows only.
func (vs *Server) setDecoupledAttestations(sBlk interfaces.SignedBeaconBlock, head state.BeaconState) (int, error) {
	p, err := decoupled.NewParticipation(head)
	if err != nil {
		return 0, err
	}
	atts, _ := vs.DecoupledFGPool.Select(func(a *ethpb.IndexedAttestationDecoupled) bool {
		if a.Data == nil || !p.Valid(a.Data) {
			return false
		}
		added, err := p.Add(a)
		return err == nil && added
	})
	return len(atts), sBlk.SetAttestationsDecoupled(atts)
}

// One aggregate per root, exactly the store's snapshot. A missing signed copy aborts, a smaller view could hide an equivocation.
func (vs *Server) setAvailableAttestations(sBlk interfaces.SignedBeaconBlock, head state.BeaconState) (votes, voters int, support uint64, err error) {
	slot := sBlk.Block().Slot()
	_, held, supported, ok := vs.ForkchoiceFetcher.DecoupledProposal(slot)
	if !ok {
		return 0, 0, 0, errors.New("no decoupled proposal")
	}
	groups := make(map[[32]byte][]primitives.ValidatorIndex)
	var roots [][32]byte
	for _, v := range held {
		if groups[v.Root] == nil {
			roots = append(roots, v.Root)
		}
		groups[v.Root] = append(groups[v.Root], v.Validator)
	}
	marks := make(map[[32]byte]bool, len(supported))
	for _, v := range supported {
		marks[v.Root] = true
	}
	size := uint64(head.NumValidators())
	atts := make([]*ethpb.AvailableAttestation, 0, len(roots))
	bits := bitfield.NewBitlist(uint64(len(roots)))
	for i, root := range roots {
		att, _, err := vs.DecoupledVotePool.Aggregate(slot-1, root, groups[root], size)
		if err != nil {
			return 0, 0, 0, err
		}
		atts = append(atts, att)
		if marks[root] {
			bits.SetBitAt(uint64(i), true)
		}
	}
	if err := sBlk.SetAvailableAttestations(atts); err != nil {
		return 0, 0, 0, err
	}
	return len(atts), len(held), bits.Count(), sBlk.SetSupportVotes(bits)
}
