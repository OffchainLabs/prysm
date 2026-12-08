package validator

import (
	"errors"
	"fmt"
	"math"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/decoupled"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/sirupsen/logrus"
)

// Matches the ssz_max of the body proof.
const maxDecoupledProofSize = 1 << 20

// AC votes and support bits from the store, FG rows from the pool, one proof over both.
func (vs *Server) setDecoupledFields(sBlk interfaces.SignedBeaconBlock, head state.BeaconState) error {
	votes, voteSigs, voters, support, err := vs.setAvailableAttestations(sBlk, head)
	if err != nil {
		return fmt.Errorf("available attestations: %w", err)
	}
	// A proof that grows with its signatures leaves the finality rows what the available votes do not use.
	budget := math.MaxInt
	if !pq.Proofs.Succinct() {
		budget = max(maxDecoupledProofSize/pq.XMSSSignatureLength-voters, 0)
	}
	rows, rowSigs, err := vs.setDecoupledAttestations(sBlk, head, budget)
	if err != nil {
		return fmt.Errorf("decoupled attestations: %w", err)
	}
	statements, err := decoupled.BlockStatements(head, votes, rows)
	if err != nil {
		return fmt.Errorf("block statements: %w", err)
	}
	proof, err := pq.ProveObserved(statements, append(voteSigs, rowSigs...), nil)
	if err != nil {
		return fmt.Errorf("block proof: %w", err)
	}
	if len(proof) > maxDecoupledProofSize {
		return fmt.Errorf("block proof of %d bytes exceeds %d", len(proof), maxDecoupledProofSize)
	}
	sBlk.SetAttestationProof(proof)
	log.WithFields(logrus.Fields{"slot": sBlk.Block().Slot(), "votes": len(votes), "voters": voters, "support": support, "finalityRows": len(rows), "proofSize": len(proof)}).Info("Built decoupled block")
	return nil
}

// First-acceptance order, each row must set a new bit in one working copy. Whole rows only.
func (vs *Server) setDecoupledAttestations(sBlk interfaces.SignedBeaconBlock, head state.BeaconState, budget int) ([]*ethpb.IndexedAttestationDecoupled, [][][]byte, error) {
	p, err := decoupled.NewParticipation(head)
	if err != nil {
		return nil, nil, err
	}
	atts, sigs := vs.DecoupledFGPool.Select(func(a *ethpb.IndexedAttestationDecoupled) bool {
		if a.Data == nil || len(a.AttestingIndices) > budget || !p.Valid(a.Data) {
			return false
		}
		added, err := p.Add(a)
		if err != nil || !added {
			return false
		}
		budget -= len(a.AttestingIndices)
		return true
	})
	return atts, sigs, sBlk.SetAttestationsDecoupled(atts)
}

// One aggregate per root, exactly the store's snapshot. A missing signed copy aborts, a smaller view could hide an equivocation.
func (vs *Server) setAvailableAttestations(sBlk interfaces.SignedBeaconBlock, head state.BeaconState) (atts []*ethpb.AvailableAttestation, sigs [][][]byte, voters int, support uint64, err error) {
	slot := sBlk.Block().Slot()
	_, held, supported, ok := vs.ForkchoiceFetcher.DecoupledProposal(slot)
	if !ok {
		return nil, nil, 0, 0, errors.New("no decoupled proposal")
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
	atts = make([]*ethpb.AvailableAttestation, 0, len(roots))
	bits := bitfield.NewBitlist(uint64(len(roots)))
	for i, root := range roots {
		att, s, err := vs.DecoupledVotePool.Aggregate(slot-1, root, groups[root], size)
		if err != nil {
			return nil, nil, 0, 0, err
		}
		atts = append(atts, att)
		sigs = append(sigs, s)
		if marks[root] {
			bits.SetBitAt(uint64(i), true)
		}
	}
	if err := sBlk.SetAvailableAttestations(atts); err != nil {
		return nil, nil, 0, 0, err
	}
	return atts, sigs, len(held), bits.Count(), sBlk.SetSupportVotes(bits)
}
