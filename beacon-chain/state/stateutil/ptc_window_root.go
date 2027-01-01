package stateutil

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/encoding/ssz"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

// PTCWindowRoot computes the merkle root of the cached PTC window.
func PTCWindowRoot(stateVersion int, ptcs []*ethpb.PTCs) ([32]byte, error) {
	roots := make([][32]byte, len(ptcs))

	var izar ethpb.PTCsIzar
	for i, ptc := range ptcs {
		if ptc == nil {
			return [32]byte{}, fmt.Errorf("invalid PTC at position %d", i)
		}

		var (
			r   [32]byte
			err error
		)
		if stateVersion >= version.Izar {
			izar.ValidatorIndices = ptc.ValidatorIndices
			r, err = izar.HashTreeRoot()
		} else {
			r, err = ptc.HashTreeRoot()
		}
		if err != nil {
			return [32]byte{}, err
		}

		roots[i] = r
	}

	return ssz.MerkleizeVector(roots, uint64(len(roots))), nil
}
