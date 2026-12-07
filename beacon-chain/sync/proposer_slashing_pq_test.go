package sync

import (
	"testing"
	"time"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"google.golang.org/protobuf/proto"
)

// TestValidateProposerSlashingPQ covers the gossip validation of PQ proposer slashings.
func TestValidateProposerSlashingPQ(t *testing.T) {
	const slot = primitives.Slot(3)
	ctx := t.Context()
	st, keys := util.NewBeaconStatePQWithXMSSKeys(t, 2, slot)
	valid := util.NewProposerSlashingPQ(t, st, keys[0], 0, slot)
	other := util.NewProposerSlashingPQ(t, st, keys[1], 1, slot)

	newService := func() *Service {
		return &Service{
			cfg:                       &config{chain: &mock.ChainService{State: st, Genesis: time.Now()}},
			seenProposerSlashingCache: lruwrpr.New(10),
		}
	}

	t.Run("valid", func(t *testing.T) {
		res, err := newService().validateProposerSlashingPQ(ctx, valid)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
	})

	t.Run("proposer already seen", func(t *testing.T) {
		s := newService()
		s.setProposerSlashingIndexSeen(0)
		res, err := s.validateProposerSlashingPQ(ctx, valid)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationIgnore, res)
	})

	t.Run("nil header", func(t *testing.T) {
		res, err := newService().validateProposerSlashingPQ(ctx, &ethpb.ProposerSlashingPQ{Header_1: valid.Header_1})
		require.ErrorIs(t, err, errNilMessage)
		require.Equal(t, pubsub.ValidationReject, res)
	})

	t.Run("equal headers", func(t *testing.T) {
		bad := proto.Clone(valid).(*ethpb.ProposerSlashingPQ)
		bad.Header_2 = bad.Header_1
		res, err := newService().validateProposerSlashingPQ(ctx, bad)
		require.ErrorContains(t, "differ", err)
		require.Equal(t, pubsub.ValidationReject, res)
	})

	t.Run("signature of another validator", func(t *testing.T) {
		bad := proto.Clone(valid).(*ethpb.ProposerSlashingPQ)
		bad.Header_2.Signature = other.Header_2.Signature
		res, err := newService().validateProposerSlashingPQ(ctx, bad)
		require.ErrorContains(t, "signature", err)
		require.Equal(t, pubsub.ValidationReject, res)
	})

	t.Run("unknown proposer", func(t *testing.T) {
		bad := proto.Clone(valid).(*ethpb.ProposerSlashingPQ)
		bad.Header_1.Header.ProposerIndex = 7
		bad.Header_2.Header.ProposerIndex = 7
		res, err := newService().validateProposerSlashingPQ(ctx, bad)
		require.NotNil(t, err)
		require.Equal(t, pubsub.ValidationReject, res)
	})
}

// TestProposerSlashingPQSubscriber checks that a received PQ proposer slashing marks its proposer as seen and lands in the pool.
func TestProposerSlashingPQSubscriber(t *testing.T) {
	const slot = primitives.Slot(3)
	ctx := t.Context()
	st, keys := util.NewBeaconStatePQWithXMSSKeys(t, 1, slot)
	slashing := util.NewProposerSlashingPQ(t, st, keys[0], 0, slot)

	pool := slashings.NewPool()
	s := &Service{
		cfg: &config{
			chain:        &mock.ChainService{State: st, Genesis: time.Now()},
			slashingPool: pool,
		},
		seenProposerSlashingCache: lruwrpr.New(10),
	}

	require.NoError(t, s.proposerSlashingSubscriber(ctx, slashing))
	require.Equal(t, true, s.hasSeenProposerSlashingIndex(0))
	pending := pool.PendingProposerSlashingsPQ(ctx, st, true /*noLimit*/)
	require.Equal(t, 1, len(pending))
	require.DeepEqual(t, slashing, pending[0])
}
