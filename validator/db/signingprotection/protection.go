package signingprotection

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

// SlotMessage is a message type signed at most once per slot.
type SlotMessage uint64

const (
	Block                    SlotMessage = 0
	AggregateAndProof        SlotMessage = 1
	PayloadAttestation       SlotMessage = 2
	ProposerPreferences      SlotMessage = 3
	ExecutionPayloadEnvelope SlotMessage = 4
)

// String returns the name of the message type.
func (m SlotMessage) String() string {
	switch m {
	case Block:
		return "block"
	case AggregateAndProof:
		return "aggregate and proof"
	case PayloadAttestation:
		return "payload attestation"
	case ProposerPreferences:
		return "proposer preferences"
	case ExecutionPayloadEnvelope:
		return "execution payload envelope"
	default:
		return fmt.Sprintf("unknown slot message %d", uint64(m))
	}
}

// CheckAndSaveAttestation records an attestation with `source` and `target` epochs for `pubkey`.
// It refuses, without recording anything, an attestation whose source is lower than the recorded source,
// or whose target is lower than or equal to the recorded target.
func (s *Store) CheckAndSaveAttestation(pubkey [PubkeyLength]byte, source, target primitives.Epoch) error {
	if source > target {
		return fmt.Errorf("%w: attestation source epoch %d is higher than target epoch %d", ErrSigningRefused, source, target)
	}

	err := s.update(pubkey, func(protection *ValidatorSigningProtection) error {
		incomingSource, incomingTarget := uint64(source), uint64(target)

		if recorded := protection.LastSignedAttestationSourceEpoch; recorded != nil && incomingSource < *recorded {
			return fmt.Errorf("%w: attestation source epoch %d is lower than recorded source epoch %d", ErrSigningRefused, incomingSource, *recorded)
		}

		if recorded := protection.LastSignedAttestationTargetEpoch; recorded != nil && incomingTarget <= *recorded {
			return fmt.Errorf("%w: attestation target epoch %d is lower than or equal to recorded target epoch %d", ErrSigningRefused, incomingTarget, *recorded)
		}

		protection.LastSignedAttestationSourceEpoch = &incomingSource
		protection.LastSignedAttestationTargetEpoch = &incomingTarget

		return nil
	})
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}

	return nil
}

// CheckAndSaveSlotMessage records a message of type `message` at `slot` for `pubkey`.
// It refuses, without recording anything, a slot lower than or equal to the recorded slot for this message type.
func (s *Store) CheckAndSaveSlotMessage(pubkey [PubkeyLength]byte, message SlotMessage, slot primitives.Slot) error {
	if _, err := slotWatermark(&ValidatorSigningProtection{}, message); err != nil {
		return fmt.Errorf("slot watermark: %w", err)
	}

	err := s.update(pubkey, func(protection *ValidatorSigningProtection) error {
		watermark, err := slotWatermark(protection, message)
		if err != nil {
			return fmt.Errorf("slot watermark: %w", err)
		}

		incomingSlot := uint64(slot)
		if recorded := *watermark; recorded != nil && incomingSlot <= *recorded {
			return fmt.Errorf("%w: %s slot %d is lower than or equal to recorded slot %d", ErrSigningRefused, message, incomingSlot, *recorded)
		}

		*watermark = &incomingSlot
		return nil
	})
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}

	return nil
}

// Spec: get_next_xmss_leaf_index
func (s *Store) NextLeaf(pubkey [PubkeyLength]byte, first, last uint32) (uint32, error) {
	leaf := uint32(0)

	err := s.update(pubkey, func(protection *ValidatorSigningProtection) error {
		next := max(protection.LastSignedLeaf+1, uint64(first))
		if next > uint64(last) {
			return fmt.Errorf("%w: all leaves up to %d are used, the key must be rotated", ErrSigningRefused, last)
		}

		protection.LastSignedLeaf = next
		leaf = uint32(next) // #nosec G115 -- At most last.
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("update: %w", err)
	}

	return leaf, nil
}

// Merge raises the watermarks of `pubkey` to those of `other`, field by field.
// It never lowers a watermark, so it can only make the protection stricter.
// TODO: Remove this last comment when we use this function.
// It is used to carry the attestation watermarks of a validator from its BLS key to its XMSS key at the fork.
func (s *Store) Merge(pubkey [PubkeyLength]byte, other *ValidatorSigningProtection) error {
	if other == nil {
		return nil
	}

	err := s.update(pubkey, func(protection *ValidatorSigningProtection) error {
		protection.LastSignedLeaf = max(protection.LastSignedLeaf, other.LastSignedLeaf)
		protection.LastSignedAttestationSourceEpoch = maxPtr(protection.LastSignedAttestationSourceEpoch, other.LastSignedAttestationSourceEpoch)
		protection.LastSignedAttestationTargetEpoch = maxPtr(protection.LastSignedAttestationTargetEpoch, other.LastSignedAttestationTargetEpoch)
		protection.LastSignedBlockSlot = maxPtr(protection.LastSignedBlockSlot, other.LastSignedBlockSlot)
		protection.LastSignedAggregateAndProofSlot = maxPtr(protection.LastSignedAggregateAndProofSlot, other.LastSignedAggregateAndProofSlot)
		protection.LastSignedPayloadAttestationSlot = maxPtr(protection.LastSignedPayloadAttestationSlot, other.LastSignedPayloadAttestationSlot)
		protection.LastSignedProposerPreferencesSlot = maxPtr(protection.LastSignedProposerPreferencesSlot, other.LastSignedProposerPreferencesSlot)
		protection.LastSignedExecutionPayloadEnvelopeSlot = maxPtr(protection.LastSignedExecutionPayloadEnvelopeSlot, other.LastSignedExecutionPayloadEnvelopeSlot)
		return nil
	})
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}

	return nil
}

// slotWatermark returns the address of the watermark of `message` in `protection`.
func slotWatermark(protection *ValidatorSigningProtection, message SlotMessage) (**uint64, error) {
	switch message {
	case Block:
		return &protection.LastSignedBlockSlot, nil
	case AggregateAndProof:
		return &protection.LastSignedAggregateAndProofSlot, nil
	case PayloadAttestation:
		return &protection.LastSignedPayloadAttestationSlot, nil
	case ProposerPreferences:
		return &protection.LastSignedProposerPreferencesSlot, nil
	case ExecutionPayloadEnvelope:
		return &protection.LastSignedExecutionPayloadEnvelopeSlot, nil
	default:
		return nil, fmt.Errorf("%w: %s", ErrSigningRefused, message)
	}
}

// maxPtr returns the highest of `a` and `b`, a nil value being lower than any value.
func maxPtr(a, b *uint64) *uint64 {
	if a == nil {
		return copyPtr(b)
	}

	if b == nil || *a >= *b {
		return copyPtr(a)
	}

	return copyPtr(b)
}

// copyPtr returns a copy of `p`.
func copyPtr(p *uint64) *uint64 {
	if p == nil {
		return nil
	}

	v := *p
	return &v
}
