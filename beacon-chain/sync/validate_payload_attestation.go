package sync

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/config/params"
	payloadattestation "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attestation"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	prysmTime "github.com/OffchainLabs/prysm/v7/time"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/pkg/errors"
)

var (
	errAlreadySeenPayloadAttestation = errors.New("payload attestation already seen for validator index")
)

func (s *Service) validatePayloadAttestation(ctx context.Context, pid peer.ID, msg *pubsub.Message) (pubsub.ValidationResult, error) {
	if pid == s.cfg.p2p.PeerID() {
		return pubsub.ValidationAccept, nil
	}
	if s.cfg.initialSync.Syncing() {
		return pubsub.ValidationIgnore, nil
	}
	receivedTime := prysmTime.Now()
	ctx, span := trace.StartSpan(ctx, "sync.validatePayloadAttestation")
	defer span.End()

	if msg.Topic == nil {
		return pubsub.ValidationReject, p2p.ErrInvalidTopic
	}
	m, err := s.decodePubsubMessage(msg)
	if err != nil {
		return pubsub.ValidationReject, err
	}
	var pa payloadattestation.ROMessage
	switch att := m.(type) {
	case *eth.PayloadAttestationMessage:
		pa, err = payloadattestation.NewReadOnly(att)
	case *eth.PayloadAttestationMessageIzar:
		pa, err = payloadattestation.NewReadOnlyIzar(att)
	default:
		return pubsub.ValidationReject, errWrongMessage
	}
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	v := s.newPayloadAttestationVerifier(pa, verification.GossipPayloadAttestationMessageRequirements)

	// [REJECT] The message's slot is at or after the Gloas fork.
	if slots.ToEpoch(pa.Slot()) < params.BeaconConfig().GloasForkEpoch {
		return pubsub.ValidationReject, errors.New("payload attestation slot is before the Gloas fork")
	}
	// [REJECT] The slot of an Izar message is at or after the Izar fork.
	if pa.XMSSSignature() != nil && slots.ToEpoch(pa.Slot()) < params.BeaconConfig().IzarForkEpoch {
		return pubsub.ValidationReject, errors.New("payload attestation slot is before the Izar fork")
	}

	// [IGNORE] The message's slot is for the current slot (with a MAXIMUM_GOSSIP_CLOCK_DISPARITY allowance),
	// i.e. data.slot == current_slot.
	if err := v.VerifyCurrentSlot(); err != nil {
		return pubsub.ValidationIgnore, err
	}

	// [IGNORE] The payload_attestation_message is the first valid message received from the validator with
	// index payload_attestation_message.validator_index.
	if s.payloadAttestationCache.Seen(pa.Slot(), pa.ValidatorIndex()) {
		return pubsub.ValidationIgnore, errAlreadySeenPayloadAttestation
	}

	// [REJECT] The message's block data.beacon_block_root passes validation.
	if err := v.VerifyBlockRootValid(s.hasBadBlock); err != nil {
		return pubsub.ValidationReject, err
	}

	// [IGNORE] The message's block data.beacon_block_root has been seen (via gossip or non-gossip sources)
	// (a client MAY queue attestation for processing once the block is retrieved. Note a client might want to request payload after).
	if err := v.VerifyBlockRootSeen(s.cfg.chain.InForkchoice); err != nil {
		return s.queuePendingPayloadAttestation(ctx, pid, v, pa.Message())
	}

	if res, err := s.validatePayloadAttestationWithBlock(ctx, v, pa); res != pubsub.ValidationAccept {
		return res, err
	}

	// [IGNORE] The payload_attestation_message is the first valid message received from the validator with
	// index payload_attestation_message.validator_index (mark this payload_attestation as seen).
	if first := s.payloadAttestationCache.Add(pa.Slot(), pa.ValidatorIndex()); !first {
		return pubsub.ValidationIgnore, errAlreadySeenPayloadAttestation
	}

	msg.ValidatorData = pa.Message()
	startTime, err := slots.StartTime(s.cfg.clock.GenesisTime(), pa.Slot())
	if err == nil {
		syncPayloadAttestationArrivalDelaySeconds.Observe(receivedTime.Sub(startTime).Seconds())
	} else {
		log.WithError(err).WithField("slot", pa.Slot()).Debug("Could not compute payload attestation slot start time")
	}

	return pubsub.ValidationAccept, nil
}

func (s *Service) validatePayloadAttestationWithBlock(ctx context.Context, v verification.PayloadAttestationMsgVerifier, pa payloadattestation.ROMessage) (pubsub.ValidationResult, error) {
	// [IGNORE] The block referenced by data.beacon_block_root is at slot data.slot.
	blockSlot, err := s.cfg.chain.RecentBlockSlot(pa.BeaconBlockRoot())
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	if err := v.VerifyBlockSlotMatches(blockSlot); err != nil {
		return pubsub.ValidationIgnore, err
	}

	st, err := s.cfg.chain.PtcLookupState(ctx, pa.BeaconBlockRoot(), pa.Slot())
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	if st == nil {
		return pubsub.ValidationIgnore, errors.New("unable to find state for payload attestation")
	}

	return s.validatePayloadAttestationAgainstState(ctx, v, st)
}

func (s *Service) validatePayloadAttestationAgainstState(ctx context.Context, v verification.PayloadAttestationMsgVerifier, st state.ReadOnlyBeaconState) (pubsub.ValidationResult, error) {
	// [REJECT] The message's validator index is within the payload committee in get_ptc(state, data.slot).
	if err := v.VerifyValidatorInPTC(ctx, st); err != nil {
		if errors.Is(err, state.ErrNoPayloadCommitteeAvailable) {
			return pubsub.ValidationIgnore, err
		}
		return pubsub.ValidationReject, err
	}

	// [REJECT] payload_attestation_message.signature is valid with respect to the validator's public key.
	if err := v.VerifySignature(st); err != nil {
		return pubsub.ValidationReject, err
	}

	return pubsub.ValidationAccept, nil
}
