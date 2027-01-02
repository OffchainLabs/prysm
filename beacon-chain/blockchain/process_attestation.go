package blockchain

import (
	"context"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/attestation"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// OnAttestation is called whenever an attestation is received, verifies the attestation is valid and saves
// it to the DB. As a stateless function, this does not hold nor delay attestation based on the spec descriptions.
// The delay is handled by the caller in `processAttestations`.
//
// Spec pseudocode definition:
//
//	def on_attestation(store: Store, attestation: Attestation) -> None:
//	 """
//	 Run ``on_attestation`` upon receiving a new ``attestation`` from either within a block or directly on the wire.
//
//	 An ``attestation`` that is asserted as invalid may be valid at a later time,
//	 consider scheduling it for later processing in such case.
//	 """
//	 validate_on_attestation(store, attestation)
//	 store_target_checkpoint_state(store, attestation.data.target)
//
//	 # Get state at the `target` to fully validate attestation
//	 target_state = store.checkpoint_states[attestation.data.target]
//	 indexed_attestation = get_indexed_attestation(target_state, attestation)
//	 assert is_valid_indexed_attestation(target_state, indexed_attestation)
//
//	 # Update latest messages for attesting indices
//	 update_latest_messages(store, indexed_attestation.attesting_indices, attestation)
func (s *Service) OnAttestation(ctx context.Context, a ethpb.Att, disparity time.Duration) error {
	ctx, span := trace.StartSpan(ctx, "blockChain.onAttestation")
	defer span.End()

	if err := helpers.ValidateNilAttestation(a); err != nil {
		return err
	}
	if err := helpers.ValidateSlotTargetEpoch(a.GetData()); err != nil {
		return err
	}
	tgt := a.GetData().Target.Copy()
	if s.targetBeforeIzar(tgt.Epoch) {
		return errTargetBeforeIzar
	}

	// Note that target root check is ignored here because it was performed in sync's validation pipeline:
	// validate_aggregate_proof.go and validate_beacon_attestation.go
	// If missing target root were to fail in this method, it would have just failed in `getAttPreState`.

	// Retrieve attestation's data beacon block pre state. Advance pre state to latest epoch if necessary and
	// save it to the cache.
	baseState, err := s.getAttPreState(ctx, tgt)
	if err != nil {
		return err
	}

	// Verify attestation target is from current epoch or previous epoch.
	if err := verifyAttTargetEpoch(ctx, s.genesisTime, time.Now().Add(disparity), tgt); err != nil {
		return err
	}

	// Verify attestation beacon block is known and not from the future.
	if err := s.verifyBeaconBlock(ctx, a.GetData()); err != nil {
		return errors.Wrap(err, "could not verify attestation beacon block")
	}

	tr, err := s.cfg.ForkChoiceStore.TargetRootForEpoch(bytesutil.ToBytes32(a.GetData().BeaconBlockRoot), tgt.Epoch)
	if err != nil {
		return err
	}
	if tr != bytesutil.ToBytes32(tgt.Root) {
		return fmt.Errorf("FFG and LMD votes are not consistent, target root: %#x, canonical target root: %#x", tgt.Root, tr)
	}

	// Verify attestations can only affect the fork choice of subsequent slots.
	if err := slots.VerifyTime(s.genesisTime, a.GetData().Slot+1, disparity); err != nil {
		return err
	}

	var attestingIndices []uint64
	if a.IsSingle() {
		// A single attestation names its attester, and gossip checked it against the committee.
		attestingIndices = []uint64{uint64(a.GetAttestingIndex())}
	} else {
		// Use the target state to verify attesting indices are valid.
		committees, err := helpers.AttestationCommitteesFromState(ctx, baseState, a)
		if err != nil {
			return err
		}
		indexedAtt, err := attestation.ConvertToIndexed(ctx, a, committees...)
		if err != nil {
			return err
		}
		if err := attestation.IsValidAttestationIndices(ctx, indexedAtt, params.BeaconConfig().MaxValidatorsPerCommittee, params.BeaconConfig().MaxCommitteesPerSlot); err != nil {
			return err
		}
		attestingIndices = indexedAtt.GetAttestingIndices()
	}

	// Note that signature verification is ignored here because it was performed in sync's validation pipeline:
	// validate_aggregate_proof.go and validate_beacon_attestation.go
	// We assume trusted attestation in this function has verified signature.

	// Update forkchoice store with the new attestation for updating weight.
	attData := a.GetData()
	blockRoot := bytesutil.ToBytes32(attData.BeaconBlockRoot)
	payloadStatus := true
	if attData.Target.Epoch >= params.BeaconConfig().GloasForkEpoch {
		payloadStatus = attData.CommitteeIndex == 1
		if payloadStatus {
			if blockSlot, err := s.cfg.ForkChoiceStore.Slot(blockRoot); err == nil && blockSlot == attData.Slot {
				log.WithFields(logrus.Fields{
					"slot":            attData.Slot,
					"beaconBlockRoot": bytesutil.ShortRoot(blockRoot[:]),
				}).Debug("Skipping same-slot payload-present attestation")
				return nil
			}
		}
	}
	s.cfg.ForkChoiceStore.ProcessAttestation(ctx, attestingIndices, blockRoot, attData.Slot, payloadStatus)
	return nil
}
