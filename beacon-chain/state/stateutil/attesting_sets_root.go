package stateutil

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/encoding/ssz"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

func AttestingSetsRoot(sets []*ethpb.AttestingSet) ([32]byte, error) {
	roots := make([][32]byte, len(sets))
	for i, set := range sets {
		if set == nil {
			return [32]byte{}, fmt.Errorf("invalid attesting set at position %d", i)
		}
		r, err := set.HashTreeRoot()
		if err != nil {
			return [32]byte{}, err
		}
		roots[i] = r
	}
	return ssz.MerkleizeVector(roots, uint64(len(roots))), nil
}
