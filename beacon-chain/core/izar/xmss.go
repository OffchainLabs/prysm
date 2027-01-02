package izar

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	payloadattestation "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attestation"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/xmss"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// The state hands out keys as 48 bytes, 8 zero bytes then the XMSS key.
func VerifySigningRoot(pubkey [fieldparams.BLSPubkeyLength]byte, objectRoot [32]byte, domain, sig []byte) error {
	signingRoot, err := signing.ComputeSigningRootForRoot(objectRoot, domain)
	if err != nil {
		return err
	}
	return xmss.Verify(pubkey[stateutil.XMSSPubkeyPrefixLength:], signingRoot, sig)
}

func verifyProposerSignature(st state.ReadOnlyBeaconState, proposer primitives.ValidatorIndex, epoch primitives.Epoch, objectRoot [32]byte, sig []byte) error {
	domain, err := signing.Domain(st.Fork(), epoch, params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
	if err != nil {
		return err
	}
	return VerifySigningRoot(st.PubkeyAtIndex(proposer), objectRoot, domain, sig)
}

// Spec: verify_block_signature
func VerifyBlockSignature(st state.ReadOnlyBeaconState, signed interfaces.ReadOnlySignedBeaconBlock) error {
	blk := signed.Block()
	root, err := blk.HashTreeRoot()
	if err != nil {
		return err
	}
	return verifyProposerSignature(st, blk.ProposerIndex(), slots.ToEpoch(st.Slot()), root, signed.XMSSSignature())
}

// Spec: process_proposer_slashing
func VerifyBlockHeaderSignature(st state.ReadOnlyBeaconState, signed *ethpb.SignedBeaconBlockHeaderIzar) error {
	root, err := signed.Header.HashTreeRoot()
	if err != nil {
		return err
	}
	return verifyProposerSignature(st, signed.Header.ProposerIndex, slots.ToEpoch(signed.Header.Slot), root, signed.Signature)
}

// Spec: verify_execution_payload_bid_signature
func VerifyExecutionPayloadBidSignature(st state.ReadOnlyBeaconState, signedBid interfaces.ROSignedExecutionPayloadBid) error {
	bid := signedBid.Bid()
	pubkey, err := st.BuilderPubkey(bid.BuilderIndex())
	if err != nil {
		return errors.Wrap(err, "failed to get builder pubkey")
	}
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(bid.Slot()), params.BeaconConfig().DomainBeaconBuilder, st.GenesisValidatorsRoot())
	if err != nil {
		return errors.Wrap(err, "failed to compute signing domain")
	}
	signingRoot, err := signedBid.SigningRoot(domain)
	if err != nil {
		return errors.Wrap(err, "failed to compute signing root")
	}
	return xmss.Verify(pubkey[stateutil.XMSSPubkeyPrefixLength:], signingRoot, signedBid.XMSSSignature())
}

// Spec: verify_execution_payload_envelope_signature
func VerifyExecutionPayloadEnvelopeSignature(st state.ReadOnlyBeaconState, signed interfaces.ROSignedExecutionPayloadEnvelope) error {
	envelope, err := signed.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	var pubkey [fieldparams.BLSPubkeyLength]byte
	if envelope.BuilderIndex() == params.BeaconConfig().BuilderIndexSelfBuild {
		header := st.LatestBlockHeader()
		if header == nil {
			return errors.New("latest block header is nil")
		}
		pubkey = st.PubkeyAtIndex(header.ProposerIndex)
	} else {
		pubkey, err = st.BuilderPubkey(envelope.BuilderIndex())
		if err != nil {
			return errors.Wrap(err, "failed to get builder pubkey")
		}
	}
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(envelope.Slot()), params.BeaconConfig().DomainBeaconBuilder, st.GenesisValidatorsRoot())
	if err != nil {
		return errors.Wrap(err, "failed to compute signing domain")
	}
	signingRoot, err := signed.SigningRoot(domain)
	if err != nil {
		return errors.Wrap(err, "failed to compute signing root")
	}
	return xmss.Verify(pubkey[stateutil.XMSSPubkeyPrefixLength:], signingRoot, signed.XMSSSignature())
}

// Spec: validate_payload_attestation_message_gossip, the signature condition.
func VerifyPayloadAttestationMessageSignature(st state.ReadOnlyBeaconState, msg payloadattestation.ROMessage) error {
	if uint64(msg.ValidatorIndex()) >= uint64(st.NumValidators()) {
		return errors.Errorf("payload attester %d is not a validator", msg.ValidatorIndex())
	}
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(msg.Slot()), params.BeaconConfig().DomainPTCAttester, st.GenesisValidatorsRoot())
	if err != nil {
		return errors.Wrap(err, "failed to compute signing domain")
	}
	signingRoot, err := msg.SigningRoot(domain)
	if err != nil {
		return errors.Wrap(err, "failed to compute signing root")
	}
	pubkey := st.PubkeyAtIndex(msg.ValidatorIndex())
	return xmss.Verify(pubkey[stateutil.XMSSPubkeyPrefixLength:], signingRoot, msg.XMSSSignature())
}
