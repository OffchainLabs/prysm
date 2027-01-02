package izarpool

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func poolAttestation(epoch primitives.Epoch, slot primitives.Slot, attester primitives.ValidatorIndex) *ethpb.SingleAttestationIzar {
	return &ethpb.SingleAttestationIzar{
		AttesterIndex: attester,
		Data: &ethpb.AttestationData{
			Slot:   slot,
			Source: &ethpb.Checkpoint{},
			Target: &ethpb.Checkpoint{Epoch: epoch},
		},
	}
}

func TestPool_SaveKeepsFirstPerValidatorAndTargetEpoch(t *testing.T) {
	p := New()
	first := poolAttestation(3, 96, 7)
	require.Equal(t, true, p.Save(first))
	require.Equal(t, false, p.Save(poolAttestation(3, 97, 7)))
	otherValidator := poolAttestation(3, 96, 8)
	require.Equal(t, true, p.Save(otherValidator))
	otherEpoch := poolAttestation(4, 128, 7)
	require.Equal(t, true, p.Save(otherEpoch))

	require.DeepEqual(t, []*ethpb.SingleAttestationIzar{first, otherValidator, otherEpoch}, p.Pending())
}

func TestPool_PendingIsACopy(t *testing.T) {
	p := New()
	require.Equal(t, true, p.Save(poolAttestation(3, 96, 7)))
	pending := p.Pending()
	pending[0] = nil
	require.NotNil(t, p.Pending()[0])
}

func TestPool_TakeForkchoiceLeavesTheRestQueued(t *testing.T) {
	p := New()
	early, late, later := poolAttestation(3, 96, 1), poolAttestation(3, 97, 2), poolAttestation(3, 98, 3)
	for _, att := range []*ethpb.SingleAttestationIzar{early, late, later} {
		require.Equal(t, true, p.Save(att))
	}
	before := func(slot primitives.Slot) func(*ethpb.SingleAttestationIzar) bool {
		return func(att *ethpb.SingleAttestationIzar) bool { return att.Data.Slot < slot }
	}

	require.DeepEqual(t, []*ethpb.SingleAttestationIzar{early}, p.TakeForkchoice(before(97)))
	require.Equal(t, 0, len(p.TakeForkchoice(before(97))))
	require.DeepEqual(t, []*ethpb.SingleAttestationIzar{late, later}, p.TakeForkchoice(before(99)))
	require.Equal(t, 0, len(p.TakeForkchoice(before(99))))
	require.Equal(t, 3, len(p.Pending()))
}

func TestPool_PruneBefore(t *testing.T) {
	p := New()
	old, kept := poolAttestation(3, 96, 7), poolAttestation(4, 128, 7)
	require.Equal(t, true, p.Save(old))
	require.Equal(t, true, p.Save(kept))

	p.PruneBefore(4)
	require.DeepEqual(t, []*ethpb.SingleAttestationIzar{kept}, p.Pending())
	all := func(*ethpb.SingleAttestationIzar) bool { return true }
	require.DeepEqual(t, []*ethpb.SingleAttestationIzar{kept}, p.TakeForkchoice(all))

	require.Equal(t, false, p.Save(poolAttestation(4, 129, 7)))
	require.Equal(t, true, p.Save(poolAttestation(3, 97, 7)))
}
