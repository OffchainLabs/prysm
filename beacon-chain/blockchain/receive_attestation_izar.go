package blockchain

import (
	"context"
	"time"

	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func (s *Service) processIzarAttestations(ctx context.Context, disparity time.Duration) {
	if s.cfg.IzarAttPool == nil {
		return
	}
	if epoch := slots.ToEpoch(s.CurrentSlot()); epoch > 0 {
		s.cfg.IzarAttPool.PruneBefore(epoch - 1)
	}
	// A vote counts from the slot after its own, one that is not due yet stays queued.
	due := func(a *ethpb.SingleAttestationIzar) bool {
		return slots.VerifyTime(s.genesisTime, a.Data.Slot+1, disparity) == nil
	}
	for _, a := range s.cfg.IzarAttPool.TakeForkchoice(due) {
		if err := s.receiveAttestationNoPubsub(ctx, a, disparity); err != nil {
			log.WithError(err).WithField("slot", a.Data.Slot).Debug("Could not process attestation for fork choice")
		}
	}
}
