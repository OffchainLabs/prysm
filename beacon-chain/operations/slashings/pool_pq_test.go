package slashings

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"google.golang.org/protobuf/proto"
)

// TestPool_ProposerSlashingsPQ covers the insertion, listing and inclusion of PQ proposer slashings.
func TestPool_ProposerSlashingsPQ(t *testing.T) {
	const slot = primitives.Slot(3)
	ctx := t.Context()
	st, keys := util.NewBeaconStatePQWithXMSSKeys(t, 3, slot)
	slashings := make([]*ethpb.ProposerSlashingPQ, len(keys))
	for i, key := range keys {
		slashings[i] = util.NewProposerSlashingPQ(t, st, key, primitives.ValidatorIndex(i), slot)
	}

	t.Run("pending slashings are sorted by proposer index", func(t *testing.T) {
		p := NewPool()
		for _, i := range []int{2, 0, 1} {
			require.NoError(t, p.InsertProposerSlashingPQ(ctx, st, slashings[i]))
		}
		pending := p.PendingProposerSlashingsPQ(ctx, st, true /*noLimit*/)
		require.Equal(t, len(slashings), len(pending))
		for i := range pending {
			require.Equal(t, primitives.ValidatorIndex(i), pending[i].Header_1.Header.ProposerIndex)
		}
	})

	t.Run("duplicate proposer", func(t *testing.T) {
		p := NewPool()
		require.NoError(t, p.InsertProposerSlashingPQ(ctx, st, slashings[0]))
		require.ErrorContains(t, "already pending", p.InsertProposerSlashingPQ(ctx, st, slashings[0]))
		require.Equal(t, 1, len(p.PendingProposerSlashingsPQ(ctx, st, true /*noLimit*/)))
	})

	t.Run("invalid signature", func(t *testing.T) {
		p := NewPool()
		bad := proto.Clone(slashings[0]).(*ethpb.ProposerSlashingPQ)
		bad.Header_2.Signature = slashings[1].Header_2.Signature // Signed by another validator.
		require.ErrorContains(t, "could not verify", p.InsertProposerSlashingPQ(ctx, st, bad))
		require.Equal(t, 0, len(p.PendingProposerSlashingsPQ(ctx, st, true /*noLimit*/)))
	})

	t.Run("equal headers", func(t *testing.T) {
		p := NewPool()
		bad := proto.Clone(slashings[0]).(*ethpb.ProposerSlashingPQ)
		bad.Header_2 = bad.Header_1
		require.ErrorContains(t, "differ", p.InsertProposerSlashingPQ(ctx, st, bad))
	})

	t.Run("marked included", func(t *testing.T) {
		p := NewPool()
		for _, slashing := range slashings {
			require.NoError(t, p.InsertProposerSlashingPQ(ctx, st, slashing))
		}
		p.MarkIncludedProposerSlashingPQ(slashings[1])
		pending := p.PendingProposerSlashingsPQ(ctx, st, true /*noLimit*/)
		require.Equal(t, 2, len(pending))
		require.Equal(t, primitives.ValidatorIndex(0), pending[0].Header_1.Header.ProposerIndex)
		require.Equal(t, primitives.ValidatorIndex(2), pending[1].Header_1.Header.ProposerIndex)
		require.ErrorContains(t, "cannot be slashed", p.InsertProposerSlashingPQ(ctx, st, slashings[1]))
	})
}
