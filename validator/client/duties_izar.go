package client

import (
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// At Izar a validator outside the attesting set has no attester duty but can still propose.
func (v *validator) proposerOnlyDuties(prop *ethpb.ProposerDutiesResponse, indices []primitives.ValidatorIndex, rows []*ethpb.ValidatorDuty) []*ethpb.ValidatorDuty {
	if prop == nil {
		return nil
	}
	ours := make(map[primitives.ValidatorIndex]bool, len(indices))
	for _, idx := range indices {
		ours[idx] = true
	}
	for _, row := range rows {
		delete(ours, row.ValidatorIndex)
	}
	byIndex := make(map[primitives.ValidatorIndex]*ethpb.ValidatorDuty)
	var out []*ethpb.ValidatorDuty
	for _, d := range prop.Duties {
		if !ours[d.ValidatorIndex] {
			continue
		}
		row, ok := byIndex[d.ValidatorIndex]
		if !ok {
			row = &ethpb.ValidatorDuty{
				PublicKey:      d.Pubkey,
				ValidatorIndex: d.ValidatorIndex,
				AttesterSlot:   params.BeaconConfig().FarFutureSlot,
				Status:         v.statusForPubkey(d.Pubkey),
			}
			byIndex[d.ValidatorIndex] = row
			out = append(out, row)
		}
		row.ProposerSlots = append(row.ProposerSlots, d.Slot)
	}
	return out
}

func hasAttesterDuty(duty *ethpb.ValidatorDuty) bool {
	return duty.AttesterSlot != params.BeaconConfig().FarFutureSlot
}
