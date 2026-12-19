package helpers

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

var (
	ErrTooLate = errors.New("attestation is too late")
)

// ValidateNilAttestation checks if any composite field of input attestation is nil.
// Access to these nil fields will result in run time panic,
// it is recommended to run these checks as first line of defense.
func ValidateNilAttestation(attestation ethpb.Att) error {
	if attestation == nil || attestation.IsNil() {
		return errors.New("attestation is nil")
	}
	if attestation.GetData().Source == nil {
		return errors.New("attestation's source can't be nil")
	}
	if attestation.GetData().Target == nil {
		return errors.New("attestation's target can't be nil")
	}
	if attestation.IsSingle() {
		return nil
	}
	if attestation.GetAggregationBits() == nil {
		return errors.New("attestation's bitfield can't be nil")
	}
	return nil
}

// ValidateSlotTargetEpoch checks if attestation data's epoch matches target checkpoint's epoch.
// It is recommended to run `ValidateNilAttestation` first to ensure `data.Target` can't be nil.
func ValidateSlotTargetEpoch(data *ethpb.AttestationData) error {
	if slots.ToEpoch(data.Slot) != data.Target.Epoch {
		return fmt.Errorf("slot %d does not match target epoch %d", data.Slot, data.Target.Epoch)
	}
	return nil
}

// IsAggregator returns true if the signature is from the input validator. The committee
// count is provided as an argument rather than imported implementation from spec. Having
// committee count as an argument allows cheaper computation at run time.
//
// Spec pseudocode definition:
//
//	def is_aggregator(state: BeaconState, slot: Slot, index: CommitteeIndex, slot_signature: BLSSignature) -> bool:
//	 committee = get_beacon_committee(state, slot, index)
//	 modulo = max(1, len(committee) // TARGET_AGGREGATORS_PER_COMMITTEE)
//	 return bytes_to_uint64(hash(slot_signature)[0:8]) % modulo == 0
func IsAggregator(committeeCount uint64, slotSig []byte) (bool, error) {
	modulo := uint64(1)
	if committeeCount/params.BeaconConfig().TargetAggregatorsPerCommittee > 1 {
		modulo = committeeCount / params.BeaconConfig().TargetAggregatorsPerCommittee
	}

	b := hash.Hash(slotSig)
	return binary.LittleEndian.Uint64(b[:8])%modulo == 0, nil
}

// ComputeSubnetForAttestation returns the subnet for which the provided attestation will be broadcasted to.
// This differs from the spec definition by instead passing in the active validators indices in the attestation's
// given epoch.
//
// Spec pseudocode definition:
// def compute_subnet_for_attestation(committees_per_slot: uint64, slot: Slot, committee_index: CommitteeIndex) -> uint64:
//
//	"""
//	Compute the correct subnet for an attestation for Phase 0.
//	Note, this mimics expected future behavior where attestations will be mapped to their shard subnet.
//	"""
//	slots_since_epoch_start = uint64(slot % SLOTS_PER_EPOCH)
//	committees_since_epoch_start = committees_per_slot * slots_since_epoch_start
//
//	return uint64((committees_since_epoch_start + committee_index) % ATTESTATION_SUBNET_COUNT)
func ComputeSubnetForAttestation(activeValCount uint64, att ethpb.Att) uint64 {
	return ComputeSubnetFromCommitteeAndSlot(activeValCount, att.GetCommitteeIndex(), att.GetData().Slot)
}

// ComputeSubnetFromCommitteeAndSlot is a flattened version of ComputeSubnetForAttestation where we only pass in
// the relevant fields from the attestation as function arguments.
//
// Spec pseudocode definition:
// def compute_subnet_for_attestation(committees_per_slot: uint64, slot: Slot, committee_index: CommitteeIndex) -> uint64:
//
//	"""
//	Compute the correct subnet for an attestation for Phase 0.
//	Note, this mimics expected future behavior where attestations will be mapped to their shard subnet.
//	"""
//	slots_since_epoch_start = uint64(slot % SLOTS_PER_EPOCH)
//	committees_since_epoch_start = committees_per_slot * slots_since_epoch_start
//
//	return uint64((committees_since_epoch_start + committee_index) % ATTESTATION_SUBNET_COUNT)
func ComputeSubnetFromCommitteeAndSlot(activeValCount uint64, comIdx primitives.CommitteeIndex, attSlot primitives.Slot) uint64 {
	return ComputeSubnetForCommitteesPerSlot(SlotCommitteeCount(activeValCount), comIdx, attSlot)
}

// ComputeSubnetForCommitteesPerSlot is ComputeSubnetFromCommitteeAndSlot with the
// committees-per-slot supplied directly, skipping the active-validator-count lookup.
func ComputeSubnetForCommitteesPerSlot(committeesPerSlot uint64, comIdx primitives.CommitteeIndex, attSlot primitives.Slot) uint64 {
	slotSinceStart := slots.SinceEpochStarts(attSlot)
	commsSinceStart := uint64(slotSinceStart.Mul(committeesPerSlot))
	return (commsSinceStart + uint64(comIdx)) % params.BeaconConfig().AttestationSubnetCount
}

// ValidateAttestationTime validates that the attestation slot is not in the future and that its
// propagation window is still open, with clockDisparity allowed on both bounds.
func ValidateAttestationTime(attSlot primitives.Slot, genesis time.Time, clockDisparity time.Duration) error {
	attTime, err := slots.StartTime(genesis, attSlot)
	if err != nil {
		return err
	}
	currentSlot := slots.CurrentSlot(genesis)

	now := time.Now()
	upperBounds := now.Add(clockDisparity)

	lowerBoundsSlot := primitives.Slot(0)
	if currentSlot > params.BeaconConfig().AttestationPropagationSlotRange {
		lowerBoundsSlot = currentSlot - params.BeaconConfig().AttestationPropagationSlotRange
	}

	// Verify attestation slot within the time range.
	attError := fmt.Errorf(
		"attestation slot %d not within attestation propagation range of %d to %d (current slot)",
		attSlot,
		lowerBoundsSlot,
		currentSlot,
	)
	if attTime.After(upperBounds) {
		attReceivedTooEarlyCount.Inc()
		return attError
	}

	attEpoch := slots.ToEpoch(attSlot)
	deneb := attEpoch >= params.BeaconConfig().DenebForkEpoch
	lateSlot := attSlot + params.BeaconConfig().AttestationPropagationSlotRange + 1
	if deneb {
		// EIP-7045: Starting in Deneb, allow any attestations from the current or previous epoch.
		lateSlot, err = slots.EpochStart(attEpoch + 2)
		if err != nil {
			return fmt.Errorf("compute late slot for Deneb: %w", err)
		}
	}
	lateTime, err := slots.StartTime(genesis, lateSlot)
	if err != nil {
		return fmt.Errorf("compute start time for late slot: %w", err)
	}
	if !now.After(lateTime.Add(clockDisparity)) {
		return nil
	}
	if deneb {
		attError = fmt.Errorf(
			"attestation epoch %d not within current epoch %d or previous epoch",
			attEpoch,
			slots.ToEpoch(currentSlot),
		)
	} else {
		attReceivedTooLateCount.Inc()
	}
	return errors.Join(ErrTooLate, attError)
}

// VerifyCheckpointEpoch is within current epoch and previous epoch
// with respect to current time. Returns true if it's within, false if it's not.
func VerifyCheckpointEpoch(c *ethpb.Checkpoint, genesis time.Time) bool {
	currentSlot := slots.CurrentSlot(genesis)
	currentEpoch := slots.ToEpoch(currentSlot)

	var prevEpoch primitives.Epoch
	if currentEpoch > 1 {
		prevEpoch = currentEpoch - 1
	}

	if c.Epoch != prevEpoch && c.Epoch != currentEpoch {
		return false
	}

	return true
}
