package decoupled

import (
	"fmt"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	"github.com/OffchainLabs/prysm/v7/validator/xmsssigner"
)

// One statement per aggregate then one per row, the order the proposer proves in.
func BlockStatements(st state.ReadOnlyBeaconState, votes []*ethpb.AvailableAttestation, atts []*ethpb.IndexedAttestationDecoupled) ([]pq.Statement, error) {
	statements := make([]pq.Statement, 0, len(votes)+len(atts))
	for _, a := range votes {
		if a.Data == nil {
			return nil, errNilAttestationData
		}
		domain, err := AvailableDomain(st, a.Data.Slot)
		if err != nil {
			return nil, err
		}
		indices := a.AggregationBits.BitIndices()
		pubkeys := make([][]byte, 0, len(indices))
		for _, i := range indices {
			pk, err := pubkey(st, primitives.ValidatorIndex(i))
			if err != nil {
				return nil, err
			}
			pubkeys = append(pubkeys, pk)
		}
		s, err := statement(a.Data, domain, a.Data.Slot, signingprotection.AvailableAttestation, pubkeys)
		if err != nil {
			return nil, err
		}
		statements = append(statements, s)
	}
	if len(atts) == 0 {
		return statements, nil
	}
	domain, err := FinalityDomain(st)
	if err != nil {
		return nil, err
	}
	for _, a := range atts {
		if a.Data == nil {
			return nil, errNilAttestationData
		}
		pubkeys := make([][]byte, 0, len(a.AttestingIndices))
		for _, i := range a.AttestingIndices {
			pk, err := pubkey(st, primitives.ValidatorIndex(i))
			if err != nil {
				return nil, err
			}
			pubkeys = append(pubkeys, pk)
		}
		s, err := statement(a.Data, domain, a.Slot, signingprotection.FinalityAttestation, pubkeys)
		if err != nil {
			return nil, err
		}
		statements = append(statements, s)
	}
	return statements, nil
}

func statement(data ssz.HashRoot, domain []byte, slot primitives.Slot, message signingprotection.SlotMessage, pubkeys [][]byte) (pq.Statement, error) {
	root, err := signing.ComputeSigningRoot(data, domain)
	if err != nil {
		return pq.Statement{}, err
	}
	leaf, err := xmsssigner.SlotLeafIndex(slot, message)
	if err != nil {
		return pq.Statement{}, err
	}
	return pq.Statement{Pubkeys: pubkeys, LeafIndex: leaf, Message: root}, nil
}

// Spec: process_stark over the body's available attestations and finality rows.
func VerifyBlockProof(st state.ReadOnlyBeaconState, votes []*ethpb.AvailableAttestation, atts []*ethpb.IndexedAttestationDecoupled, proof []byte) error {
	statements, err := BlockStatements(st, votes, atts)
	if err != nil {
		return err
	}
	if err := pq.Proofs.Verify(statements, proof); err != nil {
		return fmt.Errorf("block proof: %w", err)
	}
	return nil
}
