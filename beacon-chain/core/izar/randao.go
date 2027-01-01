package izar

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/crypto/vrf"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: process_randao, the is_valid_vrf_proof check
func VerifyRandaoReveal(ctx context.Context, st state.ReadOnlyBeaconState, body interfaces.ReadOnlyBeaconBlockBody) error {
	proposer, err := helpers.BeaconProposerIndex(ctx, st)
	if err != nil {
		return errors.Wrap(err, "could not get beacon proposer index")
	}
	proof, err := body.VRFProof()
	if err != nil {
		return err
	}
	root, err := st.VrfRootAtIndex(proposer)
	if err != nil {
		return err
	}
	return vrf.Verify(root[:], uint64(st.Slot()), proof)
}

// Spec: process_randao, the mix
func ProcessRandaoNoVerify(st state.BeaconState, body interfaces.ReadOnlyBeaconBlockBody) error {
	proof, err := body.VRFProof()
	if err != nil {
		return err
	}
	if len(proof) != vrf.ProofLength {
		return fmt.Errorf("%w: proof of %d bytes, want %d", vrf.ErrInvalidProof, len(proof), vrf.ProofLength)
	}
	index := uint64(slots.ToEpoch(st.Slot()) % params.BeaconConfig().EpochsPerHistoricalVector)
	prev, err := st.RandaoMixAtIndex(index)
	if err != nil {
		return err
	}
	domain := params.BeaconConfig().DomainRandao
	buf := make([]byte, 0, len(prev)+vrf.SecretLength+len(domain))
	buf = append(buf, prev...)
	buf = append(buf, proof[:vrf.SecretLength]...)
	buf = append(buf, domain[:]...)
	return st.UpdateRandaoMixesAtIndex(index, hash.Hash(buf))
}
