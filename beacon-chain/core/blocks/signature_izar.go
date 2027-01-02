package blocks

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/pkg/errors"
)

func verifyBlockSignatureIzar(st state.ReadOnlyBeaconState, blk interfaces.ReadOnlySignedBeaconBlock, blkRoot [32]byte, domain []byte) error {
	proposer := blk.Block().ProposerIndex()
	if uint64(proposer) >= uint64(st.NumValidators()) {
		return errors.Wrapf(ErrInvalidProposerIndex, "index %d", proposer)
	}
	if err := izar.VerifySigningRoot(st.PubkeyAtIndex(proposer), blkRoot, domain, blk.XMSSSignature()); err != nil {
		return ErrInvalidSignature
	}
	return nil
}
