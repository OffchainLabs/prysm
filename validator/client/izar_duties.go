package client

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/sirupsen/logrus"
	"google.golang.org/protobuf/proto"
)

const izarSignedPreferencesSlotsKept = 1024

var errNoIzarSigner = errors.New("no XMSS signer: the XMSS keys are not loaded")

type izarSignedPreferences struct {
	mu     sync.Mutex
	bySlot map[primitives.Slot]*ethpb.SignedProposerPreferences
}

func (v *validator) performRoleIzar(ctx context.Context, role validatorRole, slot primitives.Slot, pubKey [fieldparams.BLSPubkeyLength]byte) {
	logger := log.WithFields(logrus.Fields{
		"pubkey": fmt.Sprintf("%#x", bytesutil.Trunc(pubKey[:])),
		"slot":   slot,
	})

	var err error
	switch role {
	case roleAttester:
		err = v.submitAttestationIzar(ctx, slot, pubKey)
	case roleProposer:
		err = v.proposeBlockIzar(ctx, slot, pubKey)
	case rolePTCMember:
		// The Gloas flow signs with the XMSS key at Izar.
		v.SubmitPayloadAttestation(ctx, slot, pubKey)
	case roleUnknown:
		logger.Trace("No active roles, doing nothing")
	default:
		logger.WithField("role", role).Warn("Unhandled role in the Izar fork")
	}

	if err != nil {
		logger.WithError(err).WithField("role", role).Error("Could not perform duty in the Izar fork")
	}
}

func (v *validator) izarSigningContext(pubKey [fieldparams.BLSPubkeyLength]byte) (
	[fieldparams.XMSSPubkeyLength]byte,
	iface.IzarValidatorClient,
	error,
) {
	client, ok := v.izarClient()
	if !ok {
		return [fieldparams.XMSSPubkeyLength]byte{}, nil, errors.New("the validator client has no Izar beacon API client")
	}

	if v.izarSigner == nil {
		return [fieldparams.XMSSPubkeyLength]byte{}, nil, errNoIzarSigner
	}

	xmssKey, ok := v.izarKeys.XMSSPubkey(pubKey)
	if !ok {
		return [fieldparams.XMSSPubkeyLength]byte{}, nil, fmt.Errorf("no XMSS key for %#x", pubKey)
	}

	return xmssKey, client, nil
}

func (v *validator) izarSigningRoot(ctx context.Context, object ssz.HashRoot, epoch primitives.Epoch, domainType [4]byte) ([32]byte, error) {
	domain, err := v.domainData(ctx, epoch, domainType[:])
	if err != nil {
		return [32]byte{}, fmt.Errorf("domain data: %w", err)
	}

	root, err := signing.ComputeSigningRoot(object, domain.SignatureDomain)
	if err != nil {
		return [32]byte{}, fmt.Errorf("signing root: %w", err)
	}

	return root, nil
}

func (v *validator) submitAttestationIzar(ctx context.Context, slot primitives.Slot, pubKey [fieldparams.BLSPubkeyLength]byte) error {
	xmssKey, client, err := v.izarSigningContext(pubKey)
	if err != nil {
		return fmt.Errorf("signing context: %w", err)
	}

	v.waitUntilAttestationDueOrValidBlock(ctx, slot)

	duty, err := v.duty(pubKey)
	if err != nil {
		return fmt.Errorf("duty: %w", err)
	}

	if duty.CommitteeLength == 0 {
		return nil
	}

	data, err := v.getAttestationData(ctx, slot, duty.CommitteeIndex)
	if err != nil {
		return fmt.Errorf("attestation data: %w", err)
	}

	// The signing protection records the target epoch, and an Izar attestation signs the payload status in its index.
	epoch := slots.ToEpoch(slot)
	if data.Slot != slot || data.Source == nil || data.Target == nil || data.Target.Epoch != epoch || data.CommitteeIndex > 1 {
		return fmt.Errorf("attestation data for slot %d, target epoch %d and index %d is not signable at slot %d",
			data.Slot, data.GetTarget().GetEpoch(), data.CommitteeIndex, slot)
	}

	root, err := v.izarSigningRoot(ctx, data, data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester)
	if err != nil {
		return fmt.Errorf("attestation signing root: %w", err)
	}

	signingStart := time.Now()
	signature, err := v.izarSigner.SignAttestation(xmssKey, data.Source.Epoch, data.Target.Epoch, root)
	if err != nil {
		return fmt.Errorf("sign attestation: %w", err)
	}

	signingTime := time.Since(signingStart)
	izarAttestationSigningTime.Observe(signingTime.Seconds())

	attestation := &ethpb.SingleAttestationIzar{
		CommitteeId:   duty.CommitteeIndex,
		AttesterIndex: duty.ValidatorIndex,
		Data:          data,
		Signature:     signature[:],
	}

	if err := client.SubmitAttestationsIzar(ctx, []*ethpb.SingleAttestationIzar{attestation}); err != nil {
		if v.emitAccountMetrics {
			ValidatorAttestFailVec.WithLabelValues(fmt.Sprintf("%#x", pubKey)).Inc()
		}

		return fmt.Errorf("submit attestation: %w", err)
	}

	if slotStart, err := slots.StartTime(v.genesisTime, slot); err == nil {
		izarAttestationPublishedOffset.Observe(time.Since(slotStart).Seconds())
	}

	// Logged once per slot for all keys, by LogSubmissions.
	if err := v.saveSubmittedAttIzar(attestation, pubKey[:], signingTime); err != nil {
		if v.emitAccountMetrics {
			ValidatorAttestFailVec.WithLabelValues(fmt.Sprintf("%#x", pubKey)).Inc()
		}

		return fmt.Errorf("save the submitted attestation for logging: %w", err)
	}

	if v.emitAccountMetrics {
		ValidatorAttestSuccessVec.WithLabelValues(fmt.Sprintf("%#x", pubKey)).Inc()
		ValidatorAttestedSlotsGaugeVec.WithLabelValues(fmt.Sprintf("%#x", pubKey)).Set(float64(slot))
	}

	return nil
}

func (v *validator) proposeBlockIzar(ctx context.Context, slot primitives.Slot, pubKey [fieldparams.BLSPubkeyLength]byte) error {
	xmssKey, client, err := v.izarSigningContext(pubKey)
	if err != nil {
		return fmt.Errorf("signing context: %w", err)
	}

	if slot == 0 {
		return nil
	}

	duty, err := v.duty(pubKey)
	if err != nil {
		return fmt.Errorf("duty: %w", err)
	}

	keys, ok := v.izarKeys.Keys(pubKey)
	if !ok {
		return fmt.Errorf("no XMSS keys for %#x", pubKey)
	}

	if uint64(slot) > math.MaxUint32 {
		return fmt.Errorf("slot %d is beyond the last VRF slot", slot)
	}

	proof, err := keys.VRF.Prove(uint32(slot)) // #nosec G115 -- Checked above.
	if err != nil {
		return fmt.Errorf("VRF proof: %w", err)
	}

	randaoReveal := proof[:]

	graffiti, err := v.Graffiti(ctx, pubKey)
	if err != nil {
		log.WithError(err).Warn("Could not get graffiti, proposing without it")
		graffiti = nil
	}

	contents, err := client.ProduceBlockIzar(ctx, slot, randaoReveal, graffiti)
	if err != nil {
		return fmt.Errorf("produce block: %w", err)
	}

	block, envelope := contents.Block, contents.Envelope
	if block == nil || envelope == nil {
		return errors.New("the beacon node returned no block or no envelope")
	}

	if block.Slot != slot || block.ProposerIndex != duty.ValidatorIndex {
		return fmt.Errorf("the block of slot %d and proposer %d is not the block of slot %d and proposer %d",
			block.Slot, block.ProposerIndex, slot, duty.ValidatorIndex)
	}

	blockRoot, err := block.HashTreeRoot()
	if err != nil {
		return fmt.Errorf("block root: %w", err)
	}

	if [32]byte(envelope.BeaconBlockRoot) != blockRoot {
		return fmt.Errorf("the envelope is of block %#x instead of block %#x", envelope.BeaconBlockRoot, blockRoot)
	}

	epoch := slots.ToEpoch(slot)

	root, err := v.izarSigningRoot(ctx, block, epoch, params.BeaconConfig().DomainBeaconProposer)
	if err != nil {
		return fmt.Errorf("block signing root: %w", err)
	}

	signature, err := v.izarSigner.SignBlock(xmssKey, slot, root)
	if err != nil {
		return fmt.Errorf("sign block: %w", err)
	}

	if err := client.PublishBlockIzar(ctx, &ethpb.SignedBeaconBlockIzar{Block: block, Signature: signature[:]}); err != nil {
		if v.emitAccountMetrics {
			ValidatorProposeFailVec.WithLabelValues(fmt.Sprintf("%#x", pubKey)).Inc()
		}

		return fmt.Errorf("publish block: %w", err)
	}

	root, err = v.izarSigningRoot(ctx, envelope, epoch, params.BeaconConfig().DomainBeaconBuilder)
	if err != nil {
		return fmt.Errorf("envelope signing root: %w", err)
	}

	signature, err = v.izarSigner.Sign(xmssKey, root)
	if err != nil {
		return fmt.Errorf("sign envelope: %w", err)
	}

	signedEnvelope := &ethpb.SignedExecutionPayloadEnvelopeIzar{Message: envelope, Signature: signature[:]}
	if err := client.PublishEnvelopeIzar(ctx, signedEnvelope, contents.KzgProofs, contents.Blobs); err != nil {
		return fmt.Errorf("publish envelope: %w", err)
	}

	if v.emitAccountMetrics {
		ValidatorProposeSuccessVec.WithLabelValues(fmt.Sprintf("%#x", pubKey)).Inc()
	}

	log.WithFields(logrus.Fields{
		"slot":             slot,
		"proposerIndex":    duty.ValidatorIndex,
		"blockRoot":        bytesutil.ShortRoot(blockRoot),
		"attestationCount": len(block.Body.Attestations),
		"blobCount":        len(contents.Blobs),
		"graffiti":         string(bytesutil.SafeCopyBytes(graffiti)),
	}).Info("Submitted new Izar block and payload envelope")

	return nil
}

func (v *validator) signPayloadAttestationIzar(ctx context.Context, pubKey [fieldparams.BLSPubkeyLength]byte, data *ethpb.PayloadAttestationData) ([]byte, error) {
	xmssKey, _, err := v.izarSigningContext(pubKey)
	if err != nil {
		return nil, fmt.Errorf("signing context: %w", err)
	}

	root, err := v.izarSigningRoot(ctx, data, slots.ToEpoch(data.Slot), params.BeaconConfig().DomainPTCAttester)
	if err != nil {
		return nil, fmt.Errorf("payload attestation signing root: %w", err)
	}

	signature, err := v.izarSigner.Sign(xmssKey, root)
	if err != nil {
		return nil, fmt.Errorf("sign payload attestation: %w", err)
	}

	return signature[:], nil
}

// Every signature takes a new leaf, so a resubmission reuses the preferences already signed.
func (v *validator) signProposerPreferencesIzar(
	ctx context.Context,
	pubKey [fieldparams.BLSPubkeyLength]byte,
	preferences *ethpb.ProposerPreferences,
) (*ethpb.SignedProposerPreferences, error) {
	if signed, ok := v.izarSignedPreferences.get(preferences); ok {
		return signed, nil
	}

	xmssKey, _, err := v.izarSigningContext(pubKey)
	if err != nil {
		return nil, fmt.Errorf("signing context: %w", err)
	}

	epoch := slots.ToEpoch(preferences.ProposalSlot)
	root, err := v.izarSigningRoot(ctx, preferences, epoch, params.BeaconConfig().DomainProposerPreferences)
	if err != nil {
		return nil, fmt.Errorf("proposer preferences signing root: %w", err)
	}

	signature, err := v.izarSigner.Sign(xmssKey, root)
	if err != nil {
		return nil, fmt.Errorf("sign proposer preferences: %w", err)
	}

	signed := &ethpb.SignedProposerPreferences{Message: preferences, Signature: signature[:]}
	v.izarSignedPreferences.set(signed)

	return signed, nil
}

func (p *izarSignedPreferences) get(preferences *ethpb.ProposerPreferences) (*ethpb.SignedProposerPreferences, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	signed, ok := p.bySlot[preferences.ProposalSlot]
	if !ok || !proto.Equal(signed.Message, preferences) {
		return nil, false
	}

	return signed, true
}

func (p *izarSignedPreferences) set(signed *ethpb.SignedProposerPreferences) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.bySlot == nil {
		p.bySlot = make(map[primitives.Slot]*ethpb.SignedProposerPreferences)
	}

	slot := signed.Message.ProposalSlot
	p.bySlot[slot] = signed

	for known := range p.bySlot {
		if known+izarSignedPreferencesSlotsKept < slot {
			delete(p.bySlot, known)
		}
	}
}

func (v *validator) submitProposerPreferencesIzar(ctx context.Context, preferences []*ethpb.SignedProposerPreferences) error {
	client, ok := v.izarClient()
	if !ok {
		return errors.New("the validator client has no Izar beacon API client")
	}

	izarPreferences := make([]*ethpb.SignedProposerPreferencesIzar, 0, len(preferences))
	for _, preference := range preferences {
		izarPreferences = append(izarPreferences, &ethpb.SignedProposerPreferencesIzar{
			Message:   preference.Message,
			Signature: preference.Signature,
		})
	}

	if err := client.SubmitProposerPreferencesIzar(ctx, izarPreferences); err != nil {
		return fmt.Errorf("submit Izar proposer preferences: %w", err)
	}

	return nil
}
