package vrf

import (
	"fmt"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
	"github.com/pkg/errors"
)

const (
	// Spec: VRFProof is the revealed secret followed by its VRF_TREE_DEPTH sibling nodes.
	ProofLength  = ethxmssvrf.VrfProofLen
	SecretLength = ethxmssvrf.VrfOutputLen
)

var ErrInvalidProof = errors.New("invalid VRF proof")

// Spec: is_valid_vrf_proof
func Verify(root []byte, slot uint64, proof []byte) error {
	if len(root) != ethxmssvrf.VrfPublicKeyLen {
		return fmt.Errorf("%w: root of %d bytes, want %d", ErrInvalidProof, len(root), ethxmssvrf.VrfPublicKeyLen)
	}
	if len(proof) != ProofLength {
		return fmt.Errorf("%w: proof of %d bytes, want %d", ErrInvalidProof, len(proof), ProofLength)
	}
	if err := ethxmssvrf.VrfVerify(ethxmssvrf.VrfPublicKey(root), slot, ethxmssvrf.VrfProof(proof)); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidProof, err)
	}
	return nil
}
