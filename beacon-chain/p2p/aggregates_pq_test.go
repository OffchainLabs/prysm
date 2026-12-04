package p2p

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers/scorers"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/woof"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// acceptingValidator is a woof.Validator that accepts everything, and records the processed aggregates.
type acceptingValidator struct {
	processed chan *woof.Aggregate
}

// ValidateAggregateID accepts id.
func (*acceptingValidator) ValidateAggregateID(context.Context, string, *ethpb.AggregateID) error {
	return nil
}

// ValidateHeader accepts header.
func (*acceptingValidator) ValidateHeader(context.Context, *ethpb.SignedAggregateHeaderPQ) error {
	return nil
}

// TrackingEnd returns a minute from now.
func (*acceptingValidator) TrackingEnd(primitives.Slot) time.Time {
	return time.Now().Add(time.Minute)
}

// ProcessAggregate records aggregate.
func (v *acceptingValidator) ProcessAggregate(_ context.Context, aggregate *woof.Aggregate) error {
	v.processed <- aggregate
	return nil
}

// newAggregateService returns a service on the host of a test peer, with aggregate dissemination started.
func newAggregateService(t *testing.T, tp *p2ptest.TestP2P) *Service {
	s := &Service{
		ctx:  t.Context(),
		host: tp.BHost,
		cfg:  &Config{},
		peers: peers.NewStatus(t.Context(), &peers.StatusConfig{
			ScorerParams: &scorers.Config{BadResponsesScorerConfig: &scorers.BadResponsesScorerConfig{Threshold: 5, DecayInterval: time.Hour}},
		}),
	}

	require.NoError(t, s.startAggregateDissemination())
	t.Cleanup(s.stopAggregateDissemination)
	return s
}

// TestBroadcastAggregatePQ checks that an aggregate broadcast by a node is rebuilt by its peer over WOOF.
func TestBroadcastAggregatePQ(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.GloasForkEpoch = cfg.FuluForkEpoch + 256
	cfg.PQForkEpoch = cfg.FuluForkEpoch + 512
	cfg.InitializeForkSchedule()

	tp1, tp2 := p2ptest.NewTestP2P(t), p2ptest.NewTestP2P(t)
	s1, s2 := newAggregateService(t, tp1), newAggregateService(t, tp2)
	validator := &acceptingValidator{processed: make(chan *woof.Aggregate, 1)}
	s1.RegisterAggregateBackend(&acceptingValidator{processed: make(chan *woof.Aggregate, 1)})
	s2.RegisterAggregateBackend(validator)

	base := fmt.Sprintf(AggregateAndProofSubnetTopicFormat, params.ForkDigest(params.BeaconConfig().PQForkEpoch))
	topic := base + s1.Encoding().ProtocolSuffix()
	require.NoError(t, s1.SubscribeAggregates(topic))
	require.NoError(t, s2.SubscribeAggregates(topic))
	tp1.Connect(tp2)
	require.Eventually(t, func() bool {
		return len(s1.waggle.Peers(topic)) == 1 && len(s2.waggle.Peers(topic)) == 1
	}, 5*time.Second, 10*time.Millisecond, "waggle subscriptions did not reach the peers")

	proof := make([]byte, 100_000)
	for i := range proof {
		proof[i] = byte(i * 7)
	}

	signed := &ethpb.SignedAggregateAttestationAndProofPQ{
		Message: &ethpb.AggregateAttestationAndProofPQ{
			AggregatorIndex: 5,
			Aggregate: &ethpb.AttestationPQ{
				AggregationBits: bitfield.NewBitlist(8),
				Data: &ethpb.AttestationData{
					Slot:            3,
					BeaconBlockRoot: make([]byte, 32),
					Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
					Target:          &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
				CommitteeBits: ethpb.NewCommitteeBitsPQ(),
			},
			Proof: proof,
		},
		Signature: make([]byte, 2404),
	}

	require.NoError(t, s1.broadcastAggregatePQ(t.Context(), signed, base))

	select {
	case got := <-validator.processed:
		require.DeepEqual(t, signed, got.Signed)
		require.Equal(t, topic, got.Topic)
		require.Equal(t, tp1.BHost.ID(), got.From)
	case <-time.After(10 * time.Second):
		t.Fatal("aggregate not rebuilt by the peer")
	}

	// Broadcasting an aggregate the node already tracks does nothing.
	require.NoError(t, s1.broadcastAggregatePQ(t.Context(), signed, base))
}
