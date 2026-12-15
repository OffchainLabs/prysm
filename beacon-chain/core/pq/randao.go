package pq

import (
	"encoding/binary"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

const (
	vrfNodeLength  = fieldparams.VRFNodeLength
	vrfTreeDepth   = fieldparams.VRFProofLength - 1
	vrfProofLength = vrfNodeLength * fieldparams.VRFProofLength
)

var vrfLeafDomain = []byte("VRF_LEAF")

var ErrInvalidVRFProof = errors.New("invalid VRF proof")

// Spec: is_valid_vrf_proof
func VerifyVRFProof(st state.ReadOnlyBeaconState, proposer primitives.ValidatorIndex, slot primitives.Slot, proof []byte) error {
	if len(proof) != vrfProofLength {
		return errors.Wrapf(ErrInvalidVRFProof, "length %d", len(proof))
	}
	root, err := st.VrfRootAtIndex(proposer)
	if err != nil {
		return err
	}
	index := uint64(slot)
	node := computeVRFLeaf(proof[:vrfNodeLength], index)
	var buf [2 * vrfNodeLength]byte
	for i := 1; i <= vrfTreeDepth; i++ {
		sibling := proof[vrfNodeLength*i : vrfNodeLength*(i+1)]
		if index&1 == 1 {
			copy(buf[:vrfNodeLength], sibling)
			copy(buf[vrfNodeLength:], node[:])
		} else {
			copy(buf[:vrfNodeLength], node[:])
			copy(buf[vrfNodeLength:], sibling)
		}
		node = hash.Shake256(buf[:])
		index >>= 1
	}
	if node != root {
		return ErrInvalidVRFProof
	}
	return nil
}

// Spec: process_randao, the mix only
func MixInVRFProof(st state.BeaconState, proof []byte) error {
	if len(proof) != vrfProofLength {
		return errors.Wrapf(ErrInvalidVRFProof, "length %d", len(proof))
	}
	index := uint64(slots.ToEpoch(st.Slot()) % params.BeaconConfig().EpochsPerHistoricalVector)
	prev, err := st.RandaoMixAtIndex(index)
	if err != nil {
		return err
	}
	domain := params.BeaconConfig().DomainRandao
	buf := make([]byte, 0, len(prev)+vrfNodeLength+len(domain))
	buf = append(buf, prev...)
	buf = append(buf, proof[:vrfNodeLength]...)
	buf = append(buf, domain[:]...)
	return st.UpdateRandaoMixesAtIndex(index, hash.Hash(buf))
}

// Spec: compute_vrf_leaf
func computeVRFLeaf(secret []byte, index uint64) [vrfNodeLength]byte {
	buf := make([]byte, 0, len(vrfLeafDomain)+len(secret)+8)
	buf = append(buf, vrfLeafDomain...)
	buf = append(buf, secret...)
	return hash.Shake256(binary.LittleEndian.AppendUint64(buf, index))
}
