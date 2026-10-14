package blockchain

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	statefeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// reorgLateBlockCountAttestations is the time until the end of the slot in which we count
// attestations to see if we will reorg the incoming block
const reorgLateBlockCountAttestations = 2 * time.Second

// AttestationStateFetcher allows for retrieving a beacon state corresponding to the block
// root of an attestation's target checkpoint.
type AttestationStateFetcher interface {
	AttestationTargetState(ctx context.Context, target *ethpb.Checkpoint) (state.ReadOnlyBeaconState, error)
}

// AttestationReceiver interface defines the methods of chain service receive and processing new attestations.
type AttestationReceiver interface {
	AttestationStateFetcher
	VerifyLmdFfgConsistency(ctx context.Context, att ethpb.Att) error
	InForkchoice([32]byte) bool
}

// AttestationTargetState returns a state valid for the target epoch's committees and signature domains, its slot may be one epoch behind the target.
func (s *Service) AttestationTargetState(ctx context.Context, target *ethpb.Checkpoint) (state.ReadOnlyBeaconState, error) {
	ss, err := slots.EpochStart(target.Epoch)
	if err != nil {
		return nil, err
	}
	if err := slots.ValidateClock(ss, s.genesisTime); err != nil {
		return nil, err
	}
	// We acquire the lock here instead than on gettAttPreState because that function gets called from UpdateHead that holds a write lock
	s.cfg.ForkChoiceStore.RLock()
	defer s.cfg.ForkChoiceStore.RUnlock()
	return s.getAttPreState(ctx, target)
}

// VerifyLmdFfgConsistency verifies that attestation's LMD and FFG votes are consistency to each other.
func (s *Service) VerifyLmdFfgConsistency(ctx context.Context, a ethpb.Att) error {
	r, err := s.TargetRootForEpoch([32]byte(a.GetData().BeaconBlockRoot), a.GetData().Target.Epoch)
	if err != nil {
		return err
	}
	if !bytes.Equal(a.GetData().Target.Root, r[:]) {
		return fmt.Errorf("FFG and LMD votes are not consistent, block root: %#x, target root: %#x, canonical target root: %#x", a.GetData().BeaconBlockRoot, a.GetData().Target.Root, r)
	}
	return nil
}

// This routine processes fork choice attestations from the pool to account for validator votes and fork choice.
func (s *Service) spawnProcessAttestationsRoutine() {
	go func() {
		_, err := s.clockWaiter.WaitForClock(s.ctx)
		if err != nil {
			log.WithError(err).Error("Failed to receive genesis data")
			return
		}
		if s.genesisTime.IsZero() {
			log.Warn("ProcessAttestations routine waiting for genesis time")
			for s.genesisTime.IsZero() {
				if err := s.ctx.Err(); err != nil {
					log.WithError(err).Error("Giving up waiting for genesis time")
					return
				}
				time.Sleep(1 * time.Second)
			}
			log.Warn("Genesis time received, now available to process attestations")
		}
		// Wait for node to be synced before running the routine.
		if err := s.waitForSync(); err != nil {
			log.WithError(err).Error("Could not wait to sync")
			return
		}

		reorgInterval := params.BeaconConfig().SlotDuration() - reorgLateBlockCountAttestations
		ticker := slots.NewSlotTickerWithIntervals(s.genesisTime, []time.Duration{0, reorgInterval})
		for {
			select {
			case <-s.ctx.Done():
				ticker.Done()
				return
			case slotInterval := <-ticker.C():
				if slotInterval.Interval > 0 {
					if s.validating() {
						s.UpdateHead(s.ctx, slotInterval.Slot+1)
					}
				} else {
					s.cfg.ForkChoiceStore.Lock()
					if err := s.cfg.ForkChoiceStore.NewSlot(s.ctx, slotInterval.Slot); err != nil {
						log.WithError(err).Error("Could not process new slot")
					}
					s.cfg.ForkChoiceStore.Unlock()

					s.UpdateHead(s.ctx, slotInterval.Slot)

					// The spec requires running FCR at slot start, after attestations are applied.
					if s.fcr != nil {
						s.fcr.OnFastConfirmation(s.ctx, slotInterval.Slot)
						s.notifyFastConfirmation(slotInterval.Slot)
					}
				}
			}
		}
	}()
}

// notifyFastConfirmation emits a fast_confirmation event after every run of the fast
// confirmation rule regardless of whether the confirmed block changed.
func (s *Service) notifyFastConfirmation(currentSlot primitives.Slot) {
	root, ok := s.DecoupledConfirmed()
	if !ok {
		if s.fcr == nil {
			return
		}
		root = s.fcr.ConfirmedRoot()
	}

	s.cfg.ForkChoiceStore.RLock()
	slot, err := s.cfg.ForkChoiceStore.Slot(root)
	s.cfg.ForkChoiceStore.RUnlock()
	if err != nil {
		return
	}

	s.cfg.StateNotifier.StateFeed().Send(&feed.Event{
		Type: statefeed.FastConfirmation,
		Data: &statefeed.FastConfirmationData{
			Slot:        slot,
			BlockRoot:   root,
			CurrentSlot: currentSlot,
		},
	})
}

// UpdateHead updates the canonical head of the chain based on information from fork-choice attestations and votes.
// The caller of this function MUST NOT hold the forkchoice lock; it is acquired inside.
func (s *Service) UpdateHead(ctx context.Context, proposingSlot primitives.Slot) {
	ctx, span := trace.StartSpan(ctx, "beacon-chain.blockchain.UpdateHead")
	defer span.End()
	if !s.inRegularSync() {
		return
	}
	start := time.Now()
	s.cfg.ForkChoiceStore.Lock()
	defer s.cfg.ForkChoiceStore.Unlock()
	// This function is only called at 10 seconds or 0 seconds into the slot
	disparity := params.BeaconConfig().MaximumGossipClockDisparityDuration()
	disparity += reorgLateBlockCountAttestations

	s.processAttestations(ctx, disparity)

	processAttsElapsedTime.Observe(float64(time.Since(start).Milliseconds()))
	if s.goldilocks() != nil {
		s.publishDecoupledHead(ctx, proposingSlot)
		return
	}

	start = time.Now()
	newHeadRoot, headHash, full, err := s.cfg.ForkChoiceStore.FullHead(ctx)
	if err != nil {
		log.WithError(err).Error("Could not compute head from new attestations")
		return
	}
	newAttHeadElapsedTime.Observe(float64(time.Since(start).Milliseconds()))
	headState, headBlock, err := s.getStateAndBlock(ctx, newHeadRoot)
	if err != nil {
		log.WithError(err).Error("Could not get head block and state")
		return
	}

	var reason string
	if full {
		if buildFull, r := s.shouldBuildOnFullLocked(newHeadRoot, proposingSlot, s.proposingAt(headState, proposingSlot)); !buildFull {
			full = false
			headHash = s.cfg.ForkChoiceStore.ParentHash(newHeadRoot)
			reason = r
		}
	}
	if !s.isNewHead(newHeadRoot, full) {
		return
	}
	attr := s.getPayloadAttribute(ctx, headState, proposingSlot, newHeadRoot[:], full)
	if !attr.IsEmpty() && s.shouldOverrideFCU(newHeadRoot, proposingSlot) {
		return
	}
	fields := logrus.Fields{"newHeadRoot": fmt.Sprintf("%#x", newHeadRoot), "full": full}
	if reason != "" {
		fields["reason"] = reason
	}
	log.WithFields(fields).Debug("Head changed late in slot")
	postGloas := slots.ToEpoch(proposingSlot) >= params.BeaconConfig().GloasForkEpoch
	if postGloas {
		go s.fcuFromReorgData(headBlock, newHeadRoot, headHash, full, attr, proposingSlot)
	} else {
		fcuArgs := &fcuConfig{
			headState:     headState,
			headRoot:      newHeadRoot,
			headBlock:     headBlock,
			proposingSlot: proposingSlot,
			attributes:    attr,
		}
		go s.forkchoiceUpdateWithExecution(s.ctx, fcuArgs)
	}
	if err := s.saveHead(s.ctx, newHeadRoot, headBlock, headState, full); err != nil {
		log.WithError(err).Error("Could not save head")
	}
	s.pruneAttsFromPool(s.ctx, headState, headBlock)
}

// This processes fork choice attestations from the pool to account for validator votes and fork choice.
func (s *Service) processAttestations(ctx context.Context, disparity time.Duration) {
	var atts []ethpb.Att
	if features.Get().EnableExperimentalAttestationPool {
		atts = s.cfg.AttestationCache.ForkchoiceAttestations()
	} else {
		atts = s.cfg.AttPool.ForkchoiceAttestations()
	}

	if s.cfg.PQAttPool != nil {
		s.processPQAttestations(ctx, disparity)
	}

	for _, a := range atts {
		// Based on the spec, don't process the attestation until the subsequent slot.
		// This delays consideration in the fork choice until their slot is in the past.
		// https://github.com/ethereum/consensus-specs/blob/master/specs/phase0/fork-choice.md#validate_on_attestation
		nextSlot := a.GetData().Slot + 1
		if err := slots.VerifyTime(s.genesisTime, nextSlot, disparity); err != nil {
			continue
		}

		hasState := s.cfg.BeaconDB.HasStateSummary(ctx, bytesutil.ToBytes32(a.GetData().BeaconBlockRoot))
		hasBlock := s.hasBlock(ctx, bytesutil.ToBytes32(a.GetData().BeaconBlockRoot))
		if !(hasState && hasBlock) {
			continue
		}

		if features.Get().EnableExperimentalAttestationPool {
			if err := s.cfg.AttestationCache.DeleteForkchoiceAttestation(a); err != nil {
				log.WithError(err).Error("Could not delete fork choice attestation in pool")
			}
		} else if err := s.cfg.AttPool.DeleteForkchoiceAttestation(a); err != nil {
			log.WithError(err).Error("Could not delete fork choice attestation in pool")
		}

		if !helpers.VerifyCheckpointEpoch(a.GetData().Target, s.genesisTime) {
			continue
		}

		if err := s.receiveAttestationNoPubsub(ctx, a, disparity); err != nil {
			var fields logrus.Fields
			if a.Version() >= version.Electra {
				fields = logrus.Fields{
					"slot":             a.GetData().Slot,
					"committeeCount":   a.CommitteeBitsVal().Count(),
					"committeeIndices": a.CommitteeBitsVal().BitIndices(),
					"beaconBlockRoot":  fmt.Sprintf("%#x", bytesutil.Trunc(a.GetData().BeaconBlockRoot)),
					"targetRoot":       fmt.Sprintf("%#x", bytesutil.Trunc(a.GetData().Target.Root)),
					"aggregatedCount":  a.GetAggregationBits().Count(),
				}
			} else {
				fields = logrus.Fields{
					"slot":            a.GetData().Slot,
					"committeeIndex":  a.GetData().CommitteeIndex,
					"beaconBlockRoot": fmt.Sprintf("%#x", bytesutil.Trunc(a.GetData().BeaconBlockRoot)),
					"targetRoot":      fmt.Sprintf("%#x", bytesutil.Trunc(a.GetData().Target.Root)),
					"aggregatedCount": a.GetAggregationBits().Count(),
				}
			}
			log.WithFields(fields).WithError(err).Warn("Could not process attestation for fork choice")
		}
	}
}

// receiveAttestationNoPubsub is a function that defines the operations that are performed on
// attestation that is received from regular sync. The operations consist of:
//  1. Validate attestation, update validator's latest vote
//  2. Apply fork choice to the processed attestation
//  3. Save latest head info
func (s *Service) receiveAttestationNoPubsub(ctx context.Context, att ethpb.Att, disparity time.Duration) error {
	ctx, span := trace.StartSpan(ctx, "beacon-chain.blockchain.receiveAttestationNoPubsub")
	defer span.End()

	if err := s.OnAttestation(ctx, att, disparity); err != nil {
		return errors.Wrap(err, "could not process attestation")
	}

	return nil
}

func (s *Service) processPQAttestations(ctx context.Context, disparity time.Duration) {
	currentEpoch := slots.ToEpoch(s.CurrentSlot())
	if currentEpoch > 1 {
		s.cfg.PQAttPool.PruneBefore(currentEpoch - 1)
	}
	for _, a := range s.cfg.PQAttPool.TakeForkchoice() {
		if err := s.OnAttestation(ctx, a, disparity); err != nil {
			log.WithError(err).WithFields(logrus.Fields{
				"slot":   a.GetData().Slot,
				"single": a.IsSingle(),
			}).Debug("Could not process attestation for fork choice")
		}
	}
}
