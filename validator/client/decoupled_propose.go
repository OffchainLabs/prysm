package client

import (
	"context"
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/cmd/validator/flags"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	"github.com/sirupsen/logrus"
)

func (v *validator) performRoleDecoupled(ctx context.Context, role validatorRole, slot primitives.Slot, pubKey [fieldparams.BLSPubkeyLength]byte) {
	switch role {
	case roleProposer:
		if err := v.proposeBlockDecoupled(ctx, slot, pubKey); err != nil {
			log.WithError(err).WithFields(logrus.Fields{
				"pubkey": fmt.Sprintf("%#x", bytesutil.Trunc(pubKey[:])),
				"slot":   slot,
			}).Error("Could not propose decoupled block")
		}
	case rolePTCMember:
		v.SubmitPayloadAttestation(ctx, slot, pubKey)
	case roleAvailableVoter:
		v.SubmitAvailableAttestation(ctx, slot, pubKey)
	case roleFinalityAttester:
		v.SubmitFinalityAttestation(ctx, slot, pubKey)
	case roleUnknown:
	default:
		log.WithField("role", role).Warn("Unhandled role in the decoupled fork")
	}
}

func (v *validator) proposeBlockDecoupled(ctx context.Context, slot primitives.Slot, pubKey [fieldparams.BLSPubkeyLength]byte) error {
	xmssKey, pqClient, err := v.pqSigningContext(pubKey)
	if err != nil {
		return fmt.Errorf("signing context: %w", err)
	}
	client, ok := v.validatorClient.(iface.DecoupledValidatorClient)
	if !ok {
		return errors.New("the validator client has no decoupled beacon API client")
	}
	duty, err := v.duty(pubKey)
	if err != nil {
		return fmt.Errorf("duty: %w", err)
	}
	tree, ok := v.pqKeys.VRF(pubKey)
	if !ok {
		return fmt.Errorf("no VRF tree, check --%s", flags.VRFStateURLFlag.Name)
	}
	nodes, err := tree.Proof(slot)
	if err != nil {
		return fmt.Errorf("VRF proof: %w", err)
	}
	randaoReveal := make([]byte, 0, len(nodes)*fieldparams.RootLength)
	for _, node := range nodes {
		randaoReveal = append(randaoReveal, node[:]...)
	}
	graffiti, err := v.Graffiti(ctx, pubKey)
	if err != nil {
		log.WithError(err).Warn("Could not get graffiti, proposing without it")
		graffiti = nil
	}
	contents, err := client.ProduceBlockDecoupled(ctx, slot, randaoReveal, graffiti)
	if err != nil {
		return fmt.Errorf("produce block: %w", err)
	}
	block, envelope := contents.Block, contents.Envelope
	if block == nil || envelope == nil {
		return errors.New("the beacon node returned no block or no envelope")
	}
	if block.Slot != slot || block.ProposerIndex != duty.ValidatorIndex {
		return fmt.Errorf("got block of slot %d and proposer %d, want slot %d and proposer %d", block.Slot, block.ProposerIndex, slot, duty.ValidatorIndex)
	}
	blockRoot, err := block.HashTreeRoot()
	if err != nil {
		return fmt.Errorf("block root: %w", err)
	}
	if [32]byte(envelope.BeaconBlockRoot) != blockRoot {
		return fmt.Errorf("the envelope is of block %#x instead of block %#x", envelope.BeaconBlockRoot, blockRoot)
	}
	epoch := slots.ToEpoch(slot)
	root, err := v.pqSigningRoot(ctx, block, epoch, params.BeaconConfig().DomainBeaconProposer)
	if err != nil {
		return fmt.Errorf("block signing root: %w", err)
	}
	signature, err := v.pqSigner.SignSlotMessage(xmssKey, signingprotection.Block, slot, root)
	if err != nil {
		return fmt.Errorf("sign block: %w", err)
	}
	if err := client.PublishBlockDecoupled(ctx, &ethpb.SignedBeaconBlockDecoupled{Block: block, Signature: signature[:]}); err != nil {
		return fmt.Errorf("publish block: %w", err)
	}
	root, err = v.pqSigningRoot(ctx, envelope, epoch, params.BeaconConfig().DomainBeaconBuilder)
	if err != nil {
		return fmt.Errorf("envelope signing root: %w", err)
	}
	signature, err = v.pqSigner.SignSlotMessage(xmssKey, signingprotection.ExecutionPayloadEnvelope, slot, root)
	if err != nil {
		return fmt.Errorf("sign envelope: %w", err)
	}
	signedEnvelope := &ethpb.SignedExecutionPayloadEnvelopePQ{Message: envelope, Signature: signature[:]}
	if err := pqClient.PublishEnvelopePQ(ctx, signedEnvelope, contents.KzgProofs, contents.Blobs); err != nil {
		return fmt.Errorf("publish envelope: %w", err)
	}
	log.WithFields(logrus.Fields{
		"slot":              slot,
		"proposerIndex":     duty.ValidatorIndex,
		"blockRoot":         fmt.Sprintf("%#x", bytesutil.Trunc(blockRoot[:])),
		"finalityRows":      len(block.Body.Attestations),
		"availableVoteSets": len(block.Body.AvailableAttestations),
		"blobCount":         len(contents.Blobs),
	}).Info("Submitted new decoupled block and payload envelope")
	return nil
}
