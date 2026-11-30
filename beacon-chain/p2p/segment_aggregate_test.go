package p2p

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/golang/snappy"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/sirupsen/logrus"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

// The aggregates' receive path on the node's side: the topic, its scoring, the aggregate type
// on SEACAST's path beside the payload's, and what the sync layer tells the type of each group.

// seacastPQConfig is seacastGloasConfig with the PQ fork after Gloas, so that the aggregate segment
// topic has a digest to run at.
func seacastPQConfig(t *testing.T) {
	cfg := params.MainnetTestConfig()
	if fieldparams.Preset == "minimal" {
		cfg = params.MinimalSpecConfig()
	}
	cfg.AltairForkEpoch, cfg.BellatrixForkEpoch, cfg.CapellaForkEpoch = 0, 1, 2
	cfg.DenebForkEpoch, cfg.ElectraForkEpoch, cfg.FuluForkEpoch, cfg.GloasForkEpoch = 3, 4, 5, 6
	cfg.PQForkEpoch = 7
	params.SetActiveTestCleanup(t, cfg)
}

// TestAggregateSegmentTopicScoring: the aggregate segment topic takes the segment topic's parameters.
// Its name contains the aggregate topic's, whose case needs the validator count and, without a
// chain, fails: the segment case must stay above it.
func TestAggregateSegmentTopicScoring(t *testing.T) {
	require.Equal(t, true, strings.Contains(GossipAggregateAndProofSegmentMessage, GossipAggregateAndProofMessage),
		"the aggregate segment topic's name no longer contains the aggregate's; the ordering note is stale")
	got, err := (&Service{}).topicScoreParams(AggregateAndProofSegmentTopicFormat)
	require.NoError(t, err)
	require.DeepEqual(t, segmentTopicParams(), got)
}

// TestAggregateSegmentTopicMapping: the aggregate segment topic has a message type, as every topic
// the sync layer subscribes to must, and the payload segment's message type still maps back to the
// payload's segment topic. The inverse map is filled in the topic map's order, which Go draws at
// random, so without an explicit entry this fails in about half the runs.
func TestAggregateSegmentTopicMapping(t *testing.T) {
	require.NotNil(t, GossipTopicMappings(AggregateAndProofSegmentTopicFormat, 0))
	require.Equal(t, ExecutionPayloadSegmentTopicFormat, GossipTypeMapping[reflect.TypeOf(&ethpb.ExecutionPayloadSegment{})])
}

// TestSeacastRouterOptionsAggregate: with the aggregates' segments on, the node runs the aggregate
// type beside the payload's, on the aggregate segment topic at every digest from the PQ fork on and
// on no other, under the rule the flag names, and its options build a router. Without the flag
// there is no aggregate type, and its topic is not allowed. A rule the node does not know stops
// startup.
func TestSeacastRouterOptionsAggregate(t *testing.T) {
	seacastPQConfig(t)
	for _, on := range []bool{false, true} {
		t.Run(fmt.Sprintf("aggregate flag=%v", on), func(t *testing.T) {
			reset := features.InitWithReset(&features.Flags{
				EnableSegmentedPayloadGossip:   true,
				EnableSegmentedAggregateGossip: on,
				SeacastUplinkMbps:              100,
			})
			defer reset()
			s := &Service{cfg: &Config{QueueSize: 600}}
			opts, err := s.pubsubOptions()
			require.NoError(t, err)
			require.NoError(t, newRouter(t, opts))
			for _, topic := range s.segmentPayloadType.Topics() {
				require.Equal(t, false, isAggregateSegmentTopic(topic), topic)
			}
			allowed := pubsub.NewAllowlistSubscriptionFilter(s.allTopicStrings()...)
			pqTopic := fmt.Sprintf(AggregateAndProofSegmentTopicFormat, params.ForkDigest(params.BeaconConfig().PQForkEpoch)) +
				s.Encoding().ProtocolSuffix()
			require.Equal(t, on, allowed.CanSubscribe(pqTopic), "the aggregate segment topic at the PQ digest")
			gloasTopic := fmt.Sprintf(AggregateAndProofSegmentTopicFormat, params.ForkDigest(params.BeaconConfig().GloasForkEpoch)) +
				s.Encoding().ProtocolSuffix()
			require.Equal(t, false, allowed.CanSubscribe(gloasTopic), "the aggregate segment topic before the PQ fork")
			if !on {
				require.Equal(t, (*segmentgossip.AggregateType)(nil), s.segmentAggregateType)
				return
			}
			require.NotNil(t, s.segmentAggregateType)
			require.Equal(t, segmentgossip.AggregateRuleSilver, s.segmentAggregateType.Rule())
			require.Equal(t, true, slices.Contains(s.segmentAggregateType.Topics(), pqTopic), "the type's topics")
			for _, topic := range s.segmentAggregateType.Topics() {
				require.Equal(t, true, isAggregateSegmentTopic(topic), topic)
			}
		})
	}

	t.Run("forward-all", func(t *testing.T) {
		reset := features.InitWithReset(&features.Flags{EnableSegmentedPayloadGossip: true, EnableSegmentedAggregateGossip: true,
			SeacastUplinkMbps: 100, SeacastAggregateRule: "forward-all"})
		defer reset()
		s := &Service{cfg: &Config{QueueSize: 600}}
		opts, err := s.pubsubOptions()
		require.NoError(t, err)
		require.NoError(t, newRouter(t, opts))
		require.Equal(t, segmentgossip.AggregateRuleForwardAll, s.segmentAggregateType.Rule())
	})

	t.Run("an unknown rule stops startup", func(t *testing.T) {
		reset := features.InitWithReset(&features.Flags{EnableSegmentedPayloadGossip: true, EnableSegmentedAggregateGossip: true,
			SeacastUplinkMbps: 100, SeacastAggregateRule: "most-votes"})
		defer reset()
		s := &Service{cfg: &Config{QueueSize: 600}}
		_, err := s.pubsubOptions()
		require.ErrorContains(t, "most-votes", err)
	})
}

// testAggregatePQ is a signed PQ aggregate at slot 33 of committee 2 with one byte of aggregation
// bits, its proof's first byte salt.
func testAggregatePQ(bits, salt byte) *ethpb.SignedAggregateAttestationAndProofPQ {
	committee := ethpb.NewCommitteeBitsPQ()
	committee.SetBitAt(2, true)
	proof := make([]byte, 2000)
	proof[0] = salt
	return &ethpb.SignedAggregateAttestationAndProofPQ{
		Message: &ethpb.AggregateAttestationAndProofPQ{
			AggregatorIndex: 7,
			Aggregate: &ethpb.AttestationPQ{
				AggregationBits: bitfield.Bitlist{bits},
				Data: &ethpb.AttestationData{
					Slot:            primitives.Slot(33),
					BeaconBlockRoot: bytes.Repeat([]byte{0xa0}, 32),
					Source:          &ethpb.Checkpoint{Root: bytes.Repeat([]byte{0x50}, 32)},
					Target:          &ethpb.Checkpoint{Epoch: 1, Root: bytes.Repeat([]byte{0x70}, 32)},
				},
				CommitteeBits: committee,
			},
			Proof: proof,
		},
		Signature: make([]byte, fieldparams.XMSSSignatureLength),
	}
}

// aggregateNoted is the hook's lines of an aggregate group's first noting.
func aggregateNoted(t *testing.T, hook *logTest.Hook) []*logrus.Entry {
	var lines []*logrus.Entry
	for _, e := range hook.AllEntries() {
		require.NotEqual(t, segmentGroupNoted, e.Message, "an aggregate group logged as a payload's")
		if e.Message == "Aggregate segment group noted" {
			lines = append(lines, e)
		}
	}
	return lines
}

// TestAggregateGroupSeen: what the sync layer tells the aggregate type. A chunk of a group without a
// record may open it only with a claim, its own or one noted at its admission, and never once the
// group was freed. The group's first noting opens its record with its claim, count and threshold on
// its topic, ranks it, and logs one line; a second noting logs none. Of two groups of a slot and
// committee, the one with fewer votes is held. With the aggregates' path off, no chunk may open a group
// and nothing is noted.
func TestAggregateGroupSeen(t *testing.T) {
	const topic = "/eth2/ffffffff/beacon_aggregate_and_proof_segment/ssz_snappy"
	best, fewer := testAggregatePQ(0b1111, 1), testAggregatePQ(0b0111, 2)
	claimBest, ok := segmentgossip.AggregateClaim(best)
	require.Equal(t, true, ok)
	claimFewer, ok := segmentgossip.AggregateClaim(fewer)
	require.Equal(t, true, ok)
	g1, g2, g3 := [32]byte{0xa1}, [32]byte{0xa2}, [32]byte{0xa3}
	from := peer.ID("t-from")

	off := &Service{}
	require.Equal(t, false, off.AggregateGroupOpenable(g1, claimBest), "with the path off")
	off.AggregateGroupSeen(g1, topic, claimBest, 26, 13, from)

	hook := logTest.NewGlobal()
	svc := &Service{
		pubsub: p2ptest.NewTestP2P(t).PubSub(),
		segmentAggregateType: segmentgossip.NewAggregateType(segmentgossip.AggregateConfig{
			Topics: []string{topic}, UplinkMbps: 100, CurrentSlot: func() uint64 { return 40 },
		}),
	}
	agg := svc.segmentAggregateType
	require.Equal(t, false, svc.AggregateGroupOpenable(g1, nil), "a claimless chunk of an unknown group")
	require.Equal(t, true, svc.AggregateGroupOpenable(g1, claimBest), "a chunk with the claim")
	svc.AggregateGroupSeen(g1, topic, claimBest, 26, 13, from)
	require.Equal(t, 1, len(aggregateNoted(t, hook)))
	svc.AggregateGroupSeen(g1, topic, claimBest, 26, 13, peer.ID("t-other"))
	lines := aggregateNoted(t, hook)
	require.Equal(t, 1, len(lines), "lines after the second noting")
	e := lines[0]
	require.Equal(t, logrus.InfoLevel, e.Level)
	require.Equal(t, fmt.Sprintf("%#x", g1), e.Data["group"])
	require.Equal(t, uint64(40), e.Data["slot"])
	require.Equal(t, 13, e.Data["k"])
	require.Equal(t, 26, e.Data["n"])
	require.Equal(t, topic, e.Data["topic"])
	require.Equal(t, segmentgossip.AggregateVotes(segmentgossip.AggregateRankKey(claimBest)), e.Data["votes"])
	require.Equal(t, false, e.Data["held"])
	require.Equal(t, true, svc.AggregateGroupOpenable(g1, nil), "a claimless chunk of a recorded group")
	require.Equal(t, 26, agg.IndexCount(string(g1[:])))
	require.Equal(t, 13, agg.Threshold(string(g1[:])))
	got, ok := agg.TopicOf(string(g1[:]))
	require.Equal(t, true, ok)
	require.Equal(t, topic, got)

	svc.AggregateGroupSeen(g2, topic, claimFewer, 26, 13, from)
	held, ok := agg.Held(string(g2[:]))
	require.Equal(t, true, ok)
	require.Equal(t, true, held, "the group with fewer votes")
	held, _ = agg.Held(string(g1[:]))
	require.Equal(t, false, held, "the group with the most votes")

	// A claim noted at a copy's admission opens the record of a group whose chunk came without one.
	topicCopy := topic
	noted := &pubsub.Message{Message: &pubsubpb.Message{Topic: &topicCopy,
		Data: snappy.Encode(nil, segmentgossip.Attach(claimBest, make([]byte, 120)))}}
	require.Equal(t, true, agg.SeacastAdmit(string(g3[:]), noted))
	require.Equal(t, true, svc.AggregateGroupOpenable(g3, nil), "a claimless chunk of a noted group")
	svc.AggregateGroupSeen(g3, topic, nil, 26, 13, from)
	_, ok = agg.Held(string(g3[:]))
	require.Equal(t, true, ok, "the noted group's record")

	agg.Advance(41, agg.Ending(41))
	require.Equal(t, false, svc.AggregateGroupOpenable(g1, claimBest), "a freed group's chunk with the claim")
	require.Equal(t, false, svc.AggregateGroupOpenable(g1, nil), "a freed group's claimless chunk")
}

// TestSeacastAdvanceFreesAggregates (the expiry's order, on the node): the node's advance to a slot ends the
// lifetime of the aggregate groups of the slots before it in the router, then frees them in the type,
// while the payload's window moves as before. A group of slot 10 stands through the advance to 10 and
// is freed at the advance to 11, and the router learns the slot.
func TestSeacastAdvanceFreesAggregates(t *testing.T) {
	seacastPQConfig(t)
	reset := features.InitWithReset(&features.Flags{EnableSegmentedPayloadGossip: true, EnableSegmentedAggregateGossip: true,
		SeacastUplinkMbps: 100})
	defer reset()
	slot := params.BeaconConfig().SlotDuration()
	s := &Service{
		cfg:                   &Config{QueueSize: 600},
		genesisTime:           time.Now().Add(-10*slot - slot/2),
		genesisValidatorsRoot: make([]byte, 32),
	}
	opts, err := s.pubsubOptions()
	require.NoError(t, err)
	s.pubsub, err = newPubSub(t, opts)
	require.NoError(t, err)
	agg := s.segmentAggregateType
	require.NotNil(t, agg)

	s.seacastAdvance(10)
	claim, ok := segmentgossip.AggregateClaim(testAggregatePQ(0b1111, 1))
	require.Equal(t, true, ok)
	group := [32]byte{0xb7}
	s.AggregateGroupSeen(group, agg.Topics()[0], claim, 26, 13, peer.ID("t-from"))
	at, ok := agg.SlotOf(string(group[:]))
	require.Equal(t, true, ok)
	require.Equal(t, uint64(10), at)

	s.seacastAdvance(10)
	require.Equal(t, false, agg.Freed(string(group[:])), "freed within its slot")
	s.seacastAdvance(11)
	now, known := s.pubsub.SeacastSlot()
	require.Equal(t, true, known)
	require.Equal(t, uint64(11), now)
	require.Equal(t, true, agg.Freed(string(group[:])), "not freed at its slot's end")
	_, ok = agg.Held(string(group[:]))
	require.Equal(t, false, ok, "a freed group's record stands")
}
