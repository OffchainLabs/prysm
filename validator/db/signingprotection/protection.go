package signingprotection

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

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

// CheckAndSaveBlock records a block at `slot` for `pubkey`.
// It refuses, without recording anything, a slot lower than or equal to the recorded block slot.
func (s *Store) CheckAndSaveBlock(pubkey [PubkeyLength]byte, slot primitives.Slot) error {
	err := s.update(pubkey, func(protection *ValidatorSigningProtection) error {
		incomingSlot := uint64(slot)
		if recorded := protection.LastSignedBlockSlot; recorded != nil && incomingSlot <= *recorded {
			return fmt.Errorf("%w: block slot %d is lower than or equal to recorded block slot %d", ErrSigningRefused, incomingSlot, *recorded)
		}

		protection.LastSignedBlockSlot = &incomingSlot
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
		return nil
	})
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}

	return nil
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
