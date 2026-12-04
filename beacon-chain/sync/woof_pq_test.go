package sync

import (
	"errors"
	"fmt"
	"testing"
	"time"

	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/woof"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// TestInAggregationCommittee checks the search of a validator in the aggregation committees of a slot.
func TestInAggregationCommittee(t *testing.T) {
	const slot = primitives.Slot(7)

	// committees returns a committeeOf over committees, which fails beyond the last one.
	committees := func(committees ...[]primitives.ValidatorIndex) func(primitives.Slot, primitives.CommitteeIndex) ([]primitives.ValidatorIndex, error) {
		return func(s primitives.Slot, index primitives.CommitteeIndex) ([]primitives.ValidatorIndex, error) {
			require.Equal(t, slot, s)
			if uint64(index) >= uint64(len(committees)) {
				return nil, fmt.Errorf("committee index %d out of range", index)
			}

			return committees[index], nil
		}
	}

	t.Run("in the first committee", func(t *testing.T) {
		ok, err := inAggregationCommittee(committees([]primitives.ValidatorIndex{1, 2}, []primitives.ValidatorIndex{3}), slot, 2)
		require.NoError(t, err)
		require.Equal(t, true, ok)
	})

	t.Run("in the last committee", func(t *testing.T) {
		ok, err := inAggregationCommittee(committees([]primitives.ValidatorIndex{1}, []primitives.ValidatorIndex{2}, []primitives.ValidatorIndex{3}), slot, 3)
		require.NoError(t, err)
		require.Equal(t, true, ok)
	})

	t.Run("in no committee", func(t *testing.T) {
		ok, err := inAggregationCommittee(committees([]primitives.ValidatorIndex{1}, []primitives.ValidatorIndex{2}), slot, 9)
		require.NoError(t, err)
		require.Equal(t, false, ok)
	})

	t.Run("slot outside the window", func(t *testing.T) {
		_, err := inAggregationCommittee(func(primitives.Slot, primitives.CommitteeIndex) ([]primitives.ValidatorIndex, error) {
			return nil, errors.New("outside the window")
		}, slot, 1)
		require.ErrorContains(t, "outside the window", err)
	})
}

// TestAggregateValidator_TrackingEnd checks the end of the tracking window of the aggregates of a slot.
func TestAggregateValidator_TrackingEnd(t *testing.T) {
	genesis := time.Unix(1_700_000_000, 0)
	s := &Service{cfg: &config{clock: startup.NewClock(genesis, [32]byte{})}}
	v := &aggregateValidator{s: s}

	cfg := params.BeaconConfig()
	slotDuration := cfg.SlotDuration()
	want := genesis.Add(time.Duration(10+cfg.MinAttestationInclusionDelayPQ+1) * slotDuration).Add(cfg.MaximumGossipClockDisparityDuration())
	require.Equal(t, want, v.TrackingEnd(10))
}

// TestAggregateValidator_ValidateHeader checks that malformed headers are rejected before any state is read.
func TestAggregateValidator_ValidateHeader(t *testing.T) {
	v := &aggregateValidator{s: &Service{cfg: &config{}}}

	t.Run("nil header", func(t *testing.T) {
		require.ErrorIs(t, v.ValidateHeader(t.Context(), nil), woof.ErrReject)
	})

	t.Run("header without aggregate", func(t *testing.T) {
		header := &ethpb.SignedAggregateHeaderPQ{Message: &ethpb.AggregateHeaderPQ{}}
		require.ErrorIs(t, v.ValidateHeader(t.Context(), header), woof.ErrReject)
	})
}

// TestSubscribeWoof checks the subscription to the WOOF topic of a fork digest.
func TestSubscribeWoof(t *testing.T) {
	p2pService := p2ptest.NewTestP2P(t)
	s := &Service{cfg: &config{p2p: p2pService, clock: startup.NewClock(time.Now(), [32]byte{})}}
	nse := params.NetworkScheduleEntry{Epoch: params.BeaconConfig().PQForkEpoch, ForkDigest: [4]byte{1, 2, 3, 4}}

	s.subscribeWoof(nse)
	require.DeepEqual(t, []string{"/eth2/01020304/beacon_aggregate_and_proof/ssz_snappy"}, p2pService.AggregateTopics())
}

// TestUnsubscribeWoof checks the unsubscription from the WOOF topic of a fork digest, only from the PQ fork.
func TestUnsubscribeWoof(t *testing.T) {
	p2pService := p2ptest.NewTestP2P(t)
	s := &Service{cfg: &config{p2p: p2pService, clock: startup.NewClock(time.Now(), [32]byte{})}}
	nse := params.NetworkScheduleEntry{Epoch: params.BeaconConfig().PQForkEpoch, ForkDigest: [4]byte{1, 2, 3, 4}}
	s.subscribeWoof(nse)

	t.Run("before the PQ fork", func(t *testing.T) {
		before := nse
		before.Epoch--
		s.unsubscribeWoof(before)
		require.Equal(t, 1, len(p2pService.AggregateTopics()))
	})

	t.Run("from the PQ fork", func(t *testing.T) {
		s.unsubscribeWoof(nse)
		require.Equal(t, 0, len(p2pService.AggregateTopics()))
	})
}
