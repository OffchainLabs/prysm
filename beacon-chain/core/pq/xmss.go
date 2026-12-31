package pq

import (
	"fmt"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

var ErrInvalidXMSSSignature = errors.New("invalid XMSS signature")

// The state keeps keys as 48 bytes in memory, 8 zero bytes then the XMSS key.
func VerifyXMSS(pubkey []byte, message [32]byte, sig []byte) error {
	if len(pubkey) == fieldparams.BLSPubkeyLength {
		pubkey = pubkey[fieldparams.BLSPubkeyLength-fieldparams.XMSSPubkeyLength:]
	}

	if len(pubkey) != fieldparams.XMSSPubkeyLength {
		return fmt.Errorf("%w: public key of %d bytes, want %d", ErrInvalidXMSSSignature, len(pubkey), fieldparams.XMSSPubkeyLength)
	}

	if len(sig) != len(ethxmssvrf.XmssSignature{}) {
		return fmt.Errorf("%w: signature of %d bytes, want %d", ErrInvalidXMSSSignature, len(sig), len(ethxmssvrf.XmssSignature{}))
	}

	// Spec: compute_signing_root, leanXMSS signs the root padded with eight zero bytes.
	var padded ethxmssvrf.XmssMessage
	copy(padded[:], message[:])
	if err := ethxmssvrf.XmssVerify(ethxmssvrf.XmssPublicKey(pubkey), padded, ethxmssvrf.XmssSignature(sig)); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidXMSSSignature, err)
	}

	return nil
}

func VerifySigningRoot(pubkey []byte, root [32]byte, domain, sig []byte) error {
	signingRoot, err := signing.ComputeSigningRootForRoot(root, domain)
	if err != nil {
		return err
	}
	return VerifyXMSS(pubkey, signingRoot, sig)
}

func verifyProposerSignature(st state.ReadOnlyBeaconState, proposer primitives.ValidatorIndex, slot primitives.Slot, root [32]byte, sig []byte) error {
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(slot), params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
	if err != nil {
		return err
	}
	pubkey := st.PubkeyAtIndex(proposer)
	return VerifySigningRoot(pubkey[:], root, domain, sig)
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
	return VerifyXMSS(pubkey[:], signingRoot, sig)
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
	if err := VerifyXMSS(pubkey, signingRoot, signed.XMSSSignature()); err != nil {
		return errors.Wrap(err, "envelope signature")
	}
	return nil
}
