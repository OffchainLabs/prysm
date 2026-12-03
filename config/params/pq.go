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

// ValidateCommitteeCountsAtGenesis checks that each entry of X_COMMITTEE_COUNTS is at most
// max(1, min(X_MAX_COMMITTEE_COUNT_PER_SLOT, activeValidators // SLOTS_PER_EPOCH // TARGET_COMMITTEE_SIZE)), with
// `activeValidators` the number of active validators of the genesis state.
//
// Spec: the checks before accepting an enabled X_COMMITTEE_COUNTS experiment genesis.
func (b *BeaconChainConfig) ValidateCommitteeCountsAtGenesis(activeValidators uint64) error {
	limit := max(1, min(b.XMaxCommitteeCountPerSlot, activeValidators/uint64(b.SlotsPerEpoch)/b.TargetCommitteeSize))
	for i, count := range b.XCommitteeCounts {
		if count > limit {
			return fmt.Errorf(
				"X_COMMITTEE_COUNTS[%d] is %d: it must be at most %d with %d active validators at genesis",
				i, count, limit, activeValidators,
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
