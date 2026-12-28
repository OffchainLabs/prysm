package sync

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// A head state from before the PQ fork holds BLS keys, so objects of a PQ slot are checked against it advanced over the upgrade.
func (s *Service) pqVerifyingState(ctx context.Context, slot primitives.Slot) (state.ReadOnlyBeaconState, error) {
	st, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil {
		return nil, err
	}
	if st.Version() >= version.PQ || slots.ToEpoch(slot) < params.BeaconConfig().PQForkEpoch {
		return st, nil
	}
	headState, err := s.cfg.chain.HeadState(ctx)
	if err != nil {
		return nil, err
	}
	headRoot, err := s.cfg.chain.HeadRoot(ctx)
	if err != nil {
		return nil, err
	}
	return transition.ProcessSlotsUsingNextSlotCache(ctx, headState, headRoot, slot)
}
