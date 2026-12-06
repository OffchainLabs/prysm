package pq

import (
	"encoding/binary"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	"github.com/OffchainLabs/prysm/v7/validator/xmsssigner"
	"github.com/pkg/errors"
	leanpq "leanvm.org/go"
)

const xmssPubkeyLength = 32

var ErrInvalidXMSSSignature = errors.New("invalid XMSS signature")

// The state keeps keys as 48 bytes in memory, 16 zero bytes then the XMSS key.
func VerifyXMSS(pubkey []byte, leafIndex uint64, message [32]byte, sig []byte) error {
	if len(pubkey) == fieldparams.BLSPubkeyLength {
		pubkey = pubkey[fieldparams.BLSPubkeyLength-xmssPubkeyLength:]
	}

	if len(pubkey) != xmssPubkeyLength {
		return fmt.Errorf("%w: public key of %d bytes, want %d", ErrInvalidXMSSSignature, len(pubkey), xmssPubkeyLength)
	}

	signedLeaf, err := signatureLeafIndex(sig)
	if err != nil {
		return fmt.Errorf("signature leaf index: %w", err)
	}

	// The leanVM verification takes the leaf from the signature. The spec verifies at the expected leaf.
	if uint64(signedLeaf) != leafIndex {
		return fmt.Errorf("%w: signature at leaf %d, want leaf %d", ErrInvalidXMSSSignature, signedLeaf, leafIndex)
	}

	if err := leanpq.XmssVerify([32]byte(pubkey), message, leanpq.XmssSignature(sig)); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidXMSSSignature, err)
	}

	return nil
}

// signatureLeafIndex returns the leaf index an XMSS signature was made at: its first 4 bytes, little endian.
func signatureLeafIndex(sig []byte) (uint32, error) {
	if len(sig) != len(leanpq.XmssSignature{}) {
		return 0, fmt.Errorf("%w: signature of %d bytes, want %d", ErrInvalidXMSSSignature, len(sig), len(leanpq.XmssSignature{}))
	}
	return binary.LittleEndian.Uint32(sig[:4]), nil
}

// Spec: compute_xmss_leaf_index, for messages signed at a leaf of their slot
func VerifySlotMessage(pubkey []byte, message signingprotection.SlotMessage, slot primitives.Slot, root [32]byte, domain, sig []byte) error {
	signingRoot, err := signing.ComputeSigningRootForRoot(root, domain)
	if err != nil {
		return err
	}
	leafIndex, err := xmsssigner.SlotLeafIndex(slot, message)
	if err != nil {
		return err
	}
	return VerifyXMSS(pubkey, uint64(leafIndex), signingRoot, sig)
}

func verifyProposerSignature(st state.ReadOnlyBeaconState, proposer primitives.ValidatorIndex, slot primitives.Slot, root [32]byte, sig []byte) error {
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(slot), params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
	if err != nil {
		return err
	}
	pubkey := st.PubkeyAtIndex(proposer)
	return VerifySlotMessage(pubkey[:], signingprotection.Block, slot, root, domain, sig)
}

// Spec: verify_block_signature
func VerifyBlockSignature(st state.ReadOnlyBeaconState, signed interfaces.ReadOnlySignedBeaconBlock) error {
	blk := signed.Block()
	root, err := blk.HashTreeRoot()
	if err != nil {
		return err
	}
	if err := verifyProposerSignature(st, blk.ProposerIndex(), blk.Slot(), root, signed.XMSSSignature()); err != nil {
		return errors.Wrap(err, "block signature")
	}
	return nil
}

// Spec: process_proposer_slashing, the signature check
func VerifyBlockHeaderSignature(st state.ReadOnlyBeaconState, header *ethpb.SignedBeaconBlockHeaderPQ) error {
	root, err := header.Header.HashTreeRoot()
	if err != nil {
		return err
	}
	return verifyProposerSignature(st, header.Header.ProposerIndex, header.Header.Slot, root, header.Signature)
}

// Spec: verify_execution_payload_bid_signature
func VerifyBuilderBidSignature(st state.ReadOnlyBeaconState, signedBid interfaces.ROSignedExecutionPayloadBid, sig []byte) error {
	bid := signedBid.Bid()
	leafIndex, err := signatureLeafIndex(sig)
	if err != nil {
		return fmt.Errorf("signature leaf index: %w", err)
	}
	start := xmsssigner.ReservedLeafCount + xmsssigner.AttestationLeafCount
	if uint64(leafIndex) < start || uint64(leafIndex) >= start+xmsssigner.BuilderBidLeafCount {
		return errors.Wrapf(ErrInvalidXMSSSignature, "leaf %d is not a builder bid leaf", leafIndex)
	}
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(bid.Slot()), params.BeaconConfig().DomainBeaconBuilder, st.GenesisValidatorsRoot())
	if err != nil {
		return err
	}
	signingRoot, err := signedBid.SigningRoot(domain)
	if err != nil {
		return err
	}
	pubkey, err := st.BuilderPubkey(bid.BuilderIndex())
	if err != nil {
		return err
	}
	return VerifyXMSS(pubkey[:], uint64(leafIndex), signingRoot, sig)
}

// Spec: verify_execution_payload_envelope_signature
func VerifyEnvelopeSignature(st state.ReadOnlyBeaconState, signed interfaces.ROSignedExecutionPayloadEnvelope) error {
	envelope, err := signed.Envelope()
	if err != nil {
		return err
	}
	header := st.LatestBlockHeader()
	var pubkey []byte
	if envelope.BuilderIndex() == params.BeaconConfig().BuilderIndexSelfBuild {
		pk := st.PubkeyAtIndex(header.ProposerIndex)
		pubkey = pk[:]
	} else {
		pk, err := st.BuilderPubkey(envelope.BuilderIndex())
		if err != nil {
			return err
		}
		pubkey = pk[:]
	}
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(st.Slot()), params.BeaconConfig().DomainBeaconBuilder, st.GenesisValidatorsRoot())
	if err != nil {
		return err
	}
	signingRoot, err := signed.SigningRoot(domain)
	if err != nil {
		return err
	}
	leafIndex, err := xmsssigner.SlotLeafIndex(header.Slot, signingprotection.ExecutionPayloadEnvelope)
	if err != nil {
		return err
	}
	if err := VerifyXMSS(pubkey, uint64(leafIndex), signingRoot, signed.XMSSSignature()); err != nil {
		return errors.Wrap(err, "envelope signature")
	}
	return nil
}
