package p2p

import (
	"bytes"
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
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	teltest "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/testing"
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

func TestBroadcastAggregatePQ_Telemetry(t *testing.T) {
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

	c := teltest.NewCapture(t)
	pqtel.Start(c.Emitter, pqtel.Context{Network: "test", GenesisValidatorsRoot: [32]byte{1}, GenesisTime: time.Now().Add(-time.Hour), SlotDuration: 4 * time.Second, ClientCommit: "test"})
	t.Cleanup(pqtel.Stop)

	base := fmt.Sprintf(AggregateAndProofSubnetTopicFormat, params.ForkDigest(params.BeaconConfig().PQForkEpoch))
	topic := base + s1.Encoding().ProtocolSuffix()
	require.NoError(t, s1.SubscribeAggregates(topic))
	require.NoError(t, s2.SubscribeAggregates(topic))
	tp1.Connect(tp2)
	require.Eventually(t, func() bool {
		return len(s1.waggle.Peers(topic)) == 1 && len(s2.waggle.Peers(topic)) == 1
	}, 5*time.Second, 10*time.Millisecond, "waggle subscriptions did not reach the peers")

	bits, committees := bitfield.NewBitlist(8), ethpb.NewCommitteeBitsPQ()
	bits.SetBitAt(2, true)
	committees.SetBitAt(0, true)
	signed := &ethpb.SignedAggregateAttestationAndProofPQ{
		Message: &ethpb.AggregateAttestationAndProofPQ{
			AggregatorIndex: 5,
			Aggregate: &ethpb.AttestationPQ{
				AggregationBits: bits,
				Data: &ethpb.AttestationData{
					Slot:            3,
					BeaconBlockRoot: make([]byte, 32),
					Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
					Target:          &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
				CommitteeBits: committees,
			},
			Proof: bytes.Repeat([]byte{7}, 100_000),
		},
		Signature: make([]byte, 2404),
	}

	require.NoError(t, s1.broadcastAggregatePQ(t.Context(), signed, base))
	var got *woof.Aggregate
	select {
	case got = <-validator.processed:
	case <-time.After(10 * time.Second):
		t.Fatal("aggregate not rebuilt by the peer")
	}
	require.NotNil(t, got.Receipt)
	require.NoError(t, s1.broadcastAggregatePQ(t.Context(), signed, base))
	s1.woof.Close()
	require.ErrorIs(t, s1.broadcastAggregatePQ(t.Context(), signed, base), woof.ErrClosed)

	id := &ethpb.AggregateID{}
	require.NoError(t, id.UnmarshalSSZ(got.ID))
	message := map[string]any{
		"topic": topic, "transport": "waggle", "slot": int64(3), "aggregator_index": int64(5), "woof_header_root": fmt.Sprintf("%#x", id.HeaderRoot),
	}
	unexposed := map[string]any{"missing": "not_exposed"}

	records := c.Records()
	transports := teltest.Of(records, "pq.context")[0].Field("aggregate_transports").(map[string]any)
	require.Equal(t, 1, len(transports))
	policy := woof.DefaultConfig()
	require.DeepEqual(t, map[string]any{"push_phase_ms": policy.PushPhase.Milliseconds(), "request_delay_ms": policy.RequestDelay.Milliseconds()},
		transports["waggle"].(map[string]any)["dissemination_policy"])

	received := teltest.Of(records, "pq.aggregate_received")
	require.Equal(t, 1, len(received))
	require.DeepEqual(t, message, received[0].Field("message"))

	published := teltest.Of(records, "pq.aggregate_publication")
	require.Equal(t, 3, len(published))
	for i, want := range []struct{ outcome, reason, dispatch string }{
		{"accepted", "none", "not_exposed"},
		{"suppressed", "stale", "not_reached"},
		{"failed", "shutdown", "not_reached"},
	} {
		r := published[i]
		require.DeepEqual(t, message, r.Field("message"))
		require.Equal(t, want.outcome, r.Field("result", "outcome"))
		require.Equal(t, want.reason, r.Field("result", "reason"))
		require.DeepEqual(t, map[string]any{"missing": want.dispatch}, r.Field("origin_dispatch"))
		require.DeepEqual(t, unexposed, r.Field("sizes", "ssz_bytes"))
		require.DeepEqual(t, unexposed, r.Field("sizes", "compressed_payload_bytes"))
	}

	pqtel.Stop()
	for _, r := range c.Records() {
		require.NotEqual(t, "pq.aggregate_traffic", r.Event, "WOOF bytes reported as gossipsub traffic")
		require.NotEqual(t, "gossipsub", r.Field("message", "transport"))
	}
}
