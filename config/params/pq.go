package params

import (
	"fmt"
	"math/bits"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

// CommitteeCountStageEpochs is the number of epochs each committee count of X_COMMITTEE_COUNTS is held for.
const CommitteeCountStageEpochs = 8

// RotatedCommitteeCount returns the committee count of `epoch` from X_COMMITTEE_COUNTS.
// It returns false if X_COMMITTEE_COUNTS is empty.
//
// Spec: get_committee_count_per_slot, with X_COMMITTEE_COUNTS.
func (b *BeaconChainConfig) RotatedCommitteeCount(epoch primitives.Epoch) (uint64, bool) {
	if len(b.XCommitteeCounts) == 0 {
		return 0, false
	}

	stage := uint64(epoch) / CommitteeCountStageEpochs % uint64(len(b.XCommitteeCounts))
	return b.XCommitteeCounts[stage], true
}

// ValidateCommitteeCountsAtGenesis checks each entry C of X_COMMITTEE_COUNTS against `activeValidators`, the number N
// of active validators of the genesis state:
//   - C is at most max(1, min(X_MAX_COMMITTEE_COUNT_PER_SLOT, N // SLOTS_PER_EPOCH // TARGET_COMMITTEE_SIZE)).
//   - N is at least SLOTS_PER_EPOCH * C: no committee is empty.
//   - ceil(N / (SLOTS_PER_EPOCH * C)) is at most MAX_VALIDATORS_PER_COMMITTEE.
//
// Spec: the checks before accepting an enabled X_COMMITTEE_COUNTS experiment genesis.
func (b *BeaconChainConfig) ValidateCommitteeCountsAtGenesis(activeValidators uint64) error {
	slotsPerEpoch := uint64(b.SlotsPerEpoch)
	limit := max(1, min(b.XMaxCommitteeCountPerSlot, activeValidators/slotsPerEpoch/b.TargetCommitteeSize))
	for i, count := range b.XCommitteeCounts {
		if count > limit {
			return fmt.Errorf(
				"X_COMMITTEE_COUNTS[%d] is %d: it must be at most %d with %d active validators at genesis",
				i, count, limit, activeValidators,
			)
		}

		hi, committees := bits.Mul64(slotsPerEpoch, count)
		if hi != 0 || activeValidators < committees {
			return fmt.Errorf(
				"X_COMMITTEE_COUNTS[%d] is %d: %d active validators at genesis cannot fill %d committees per epoch",
				i, count, activeValidators, slotsPerEpoch*count,
			)
		}

		committeeSize := activeValidators / committees
		if activeValidators%committees != 0 {
			committeeSize++
		}

		if committeeSize > b.MaxValidatorsPerCommittee {
			return fmt.Errorf(
				"X_COMMITTEE_COUNTS[%d] is %d: committees of %d validators exceed MAX_VALIDATORS_PER_COMMITTEE (%d)",
				i, count, committeeSize, b.MaxValidatorsPerCommittee,
			)
		}
	}

	return nil
}

func (b *BeaconChainConfig) AttestationSubnetCountAtEpoch(epoch primitives.Epoch) uint64 {
	if epoch >= b.PQForkEpoch {
		return b.AttestationSubnetCountPQ
	}
	return b.AttestationSubnetCount
}

// Spec: compute_attestation_subnet_prefix_bits
func (b *BeaconChainConfig) AttestationSubnetPrefixBitsAtEpoch(epoch primitives.Epoch) uint64 {
	if epoch >= b.PQForkEpoch {
		return uint64(bits.Len64(b.AttestationSubnetCountPQ-1)) + b.AttestationSubnetExtraBits
	}
	return b.AttestationSubnetPrefixBits
}
