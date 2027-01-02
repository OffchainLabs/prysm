package sync

import (
	"context"
	"encoding/binary"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// Spec: validate_beacon_attestation_gossip, one attestation per target epoch and validator.
func izarAttCacheKey(att ethpb.Att) string {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint64(b, uint64(att.GetData().Target.Epoch))
	binary.LittleEndian.PutUint64(b[8:], uint64(att.GetAttestingIndex()))
	return string(b)
}

// A state holds three epochs of attesting sets, a block two epochs past the target no longer has the target's set.
func (s *Service) blockStateHoldsAttestingSet(blockRoot [32]byte, target primitives.Epoch) bool {
	slot, err := s.cfg.chain.RecentBlockSlot(blockRoot)
	return err == nil && slots.ToEpoch(slot) <= target+1
}

func (s *Service) processPendingAttestationIzar(ctx context.Context, att *ethpb.SingleAttestationIzar, preState state.ReadOnlyBeaconState) {
	key := izarAttCacheKey(att)
	if s.hasSeenUnaggregatedAtt(key) || !s.blockStateHoldsAttestingSet(bytesutil.ToBytes32(att.Data.BeaconBlockRoot), att.Data.Target.Epoch) {
		return
	}
	if err := izar.VerifySingleAttestationSignature(preState, att); err != nil {
		log.WithError(err).Debug("Pending attestation has an invalid signature")
		return
	}
	if !s.setSeenUnaggregatedAtt(key) {
		return
	}
	s.cfg.izarAttPool.Save(att)
	valCount, err := helpers.ActiveValidatorCount(ctx, preState, att.Data.Target.Epoch)
	if err != nil {
		log.WithError(err).Debug("Failed to retrieve active validator count")
		return
	}
	if err := s.cfg.p2p.BroadcastAttestation(ctx, helpers.ComputeSubnetForAttestation(valCount, att), att); err != nil {
		log.WithError(err).Debug("Failed to broadcast attestation")
	}
}
