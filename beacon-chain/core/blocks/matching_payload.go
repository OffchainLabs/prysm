package blocks

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
)

// MatchingPayload returns true if the attestation's committee index matches the expected payload index.
//
// For pre-Gloas forks, this always returns true.
//
// Spec v1.7.0-alpha (pseudocode):
//
//	# [New in Gloas:EIP7732]
//	if is_attestation_same_slot(state, data):
//	    assert data.index == 0
//	    payload_matches = True
//	else:
//	    slot_index = parent_slot % SLOTS_PER_HISTORICAL_ROOT
//	    payload_index = state.execution_payload_availability[slot_index]
//	    payload_matches = data.index == payload_index
func MatchingPayload(
	beaconState state.ReadOnlyBeaconState,
	beaconBlockRoot [32]byte,
	dataSlot primitives.Slot,
	parentSlot primitives.Slot,
	committeeIndex uint64,
) (bool, error) {
	if beaconState.Version() < version.Gloas {
		return true, nil
	}

	sameSlot, err := beaconState.IsAttestationSameSlot(beaconBlockRoot, dataSlot)
	if err != nil {
		return false, errors.Wrap(err, "failed to get same slot attestation status")
	}
	if sameSlot {
		if committeeIndex != 0 {
			return false, fmt.Errorf("committee index %d for same slot attestation must be 0", committeeIndex)
		}
		return true, nil
	}

	blockSlot := parentSlot
	if beaconState.Version() == version.PQ {
		blockSlot, err = pq.LatestBlockSlot(beaconState, dataSlot, parentSlot)
		if err != nil {
			return false, errors.Wrap(err, "failed to get latest block slot")
		}
	}
	executionPayloadAvail, err := beaconState.ExecutionPayloadAvailability(blockSlot)
	if err != nil {
		return false, errors.Wrap(err, "failed to get execution payload availability status")
	}
	return executionPayloadAvail == committeeIndex, nil
}
