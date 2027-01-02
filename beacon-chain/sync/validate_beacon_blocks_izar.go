package sync

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: validate_beacon_block_gossip, the signature count conditions.
func validateAttestationSignatureCounts(atts []ethpb.Att) error {
	if err := izar.VerifyAttestationSignatureCount(atts); err != nil {
		return err
	}
	for _, att := range atts {
		a, ok := att.(*ethpb.AttestationIzar)
		if !ok {
			return errors.Errorf("unexpected attestation type %T", att)
		}
		if uint64(len(a.Signatures)) != a.AggregationBits.Count() {
			return errors.Errorf("attestation has %d signatures for %d attesters", len(a.Signatures), a.AggregationBits.Count())
		}
	}
	return nil
}

// Spec: get_head_state, a head state from before the upgrade holds BLS keys.
func (s *Service) headStateIzar(ctx context.Context) (state.ReadOnlyBeaconState, error) {
	st, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil {
		return nil, err
	}
	fork := params.BeaconConfig().IzarForkEpoch
	if slots.ToEpoch(st.Slot()) >= fork {
		return st, nil
	}
	root, err := s.cfg.chain.HeadRoot(ctx)
	if err != nil {
		return nil, err
	}
	return s.cfg.chain.AttestationTargetState(ctx, &ethpb.Checkpoint{Epoch: fork, Root: root})
}
