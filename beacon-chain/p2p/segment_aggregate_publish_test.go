package p2p

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification/segmentauth"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
)

// Publishing our own aggregate, as pq-silver f06eaec1c2's publish has it
// (crates/gossip/src/handler/seacast/mod.rs:885-946): an aggregate goes as chunks unless it has no
// claim, covers more than one committee, or a group that passed its level 2 has every vote of its
// claim; then it goes whole, and none of its chunks goes out. Our own group opens settled and not
// held, and every chunk carries the claim.

// aggregatePublisher is a service with the aggregates' path, on a router whose allowlist holds the
// aggregate segment topic at the node's digest, with one peer subscribed to it when peered.
func aggregatePublisher(t *testing.T, peered bool) (*Service, string, *pubsub.Subscription) {
	t.Helper()
	svc := &Service{
		cfg:                   &Config{},
		genesisTime:           time.Now(),
		genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
	}
	digest, err := svc.currentForkDigest()
	require.NoError(t, err)
	fullTopic := fmt.Sprintf(AggregateAndProofSegmentTopicFormat, digest) + svc.Encoding().ProtocolSuffix()
	filt := pubsub.NewAllowlistSubscriptionFilter(fullTopic)
	p1 := p2ptest.NewTestP2PWithPubsubOptions(t, []pubsub.Option{pubsub.WithSubscriptionFilter(filt)})
	svc.host = p1.BHost
	svc.pubsub = p1.PubSub()
	svc.joinedTopics = map[string]*pubsub.Topic{}
	svc.segmentAggregateType = segmentgossip.NewAggregateType(segmentgossip.AggregateConfig{
		Topics: []string{fullTopic}, UplinkMbps: 100, CurrentSlot: func() uint64 { return 33 },
	})
	var sub *pubsub.Subscription
	if peered {
		p2 := p2ptest.NewTestP2P(t)
		p1.Connect(p2)
		sub, err = p2.SubscribeToTopic(fullTopic)
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			return len(svc.pubsub.ListPeers(fullTopic)) > 0
		}, 5*time.Second, 10*time.Millisecond, "libp2p mesh did not establish")
	}
	return svc, fullTopic, sub
}

// TestBroadcastAggregateSegmentsWhole: with the aggregates' path off, and for an aggregate
// without a claim (aggregation bits over 257 bytes) or of two committees, nothing goes out as chunks
// and the caller sends the aggregate whole. A group that passed its level 2 with bits 0b0111 has
// every vote of our 0b0011 and 0b0111, which go whole, and not of our 0b1111, which goes as chunks
// (Silver's our_aggregate_is_not_sent_under_one_that_has_its_votes).
func TestBroadcastAggregateSegmentsWhole(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	ctx := context.Background()

	chunked, err := (&Service{}).BroadcastAggregateSegments(ctx, testAggregatePQ(0b0111, 1))
	require.NoError(t, err)
	require.Equal(t, false, chunked, "with the path off")

	svc, topic, sub := aggregatePublisher(t, true)
	agg := svc.segmentAggregateType

	long := testAggregatePQ(0b0111, 2)
	long.Message.Aggregate.AggregationBits = bitfield.NewBitlist(2056)
	long.Message.Aggregate.AggregationBits.SetBitAt(0, true)
	_, ok := segmentgossip.AggregateClaim(long)
	require.Equal(t, false, ok, "the long aggregate has a claim")
	chunked, err = svc.BroadcastAggregateSegments(ctx, long)
	require.NoError(t, err)
	require.Equal(t, false, chunked, "an aggregate without a claim")

	two := testAggregatePQ(0b0111, 3)
	two.Message.Aggregate.CommitteeBits.SetBitAt(3, true)
	chunked, err = svc.BroadcastAggregateSegments(ctx, two)
	require.NoError(t, err)
	require.Equal(t, false, chunked, "an aggregate of two committees")

	passed, ok := segmentgossip.AggregateClaim(testAggregatePQ(0b0111, 4))
	require.Equal(t, true, ok)
	passedRoot := string(bytes.Repeat([]byte{0xd4}, 32))
	require.Equal(t, true, agg.Open(passedRoot, topic, passed, 26, 13, peer.ID("t-peer")))
	agg.Settle(passedRoot, true)

	for _, bits := range []byte{0b0011, 0b0111} {
		chunked, err = svc.BroadcastAggregateSegments(ctx, testAggregatePQ(bits, 5))
		require.NoError(t, err)
		require.Equal(t, false, chunked, "our %#b under a passed 0b0111", bits)
	}

	ours := testAggregatePQ(0b1111, 6)
	claim, ok := segmentgossip.AggregateClaim(ours)
	require.Equal(t, true, ok)
	want, err := segmentauth.SegmentMessagesForAggregate(ours, segmentauth.DefaultParams())
	require.NoError(t, err)
	chunked, err = svc.BroadcastAggregateSegments(ctx, ours)
	require.NoError(t, err)
	require.Equal(t, true, chunked, "our 0b1111 under a passed 0b0111")

	// Only our 0b1111's chunks went out, each with its claim.
	root := string(want[0].Group)
	for range want {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		msg, err := sub.Next(c)
		cancel()
		require.NoError(t, err)
		got, seg, _, err := ReadAggregateSegment(msg.GetData())
		require.NoError(t, err)
		require.DeepEqual(t, claim, got, "chunk %d's claim", seg.Index)
		require.Equal(t, root, string(seg.Group), "a chunk of another group")
	}
	c, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	_, err = sub.Next(c)
	cancel()
	require.NotNil(t, err, "a chunk beyond our group's")

	held, ok := agg.Held(root)
	require.Equal(t, true, ok, "our group's record")
	require.Equal(t, false, held, "our group is held")
	got, ok := agg.TopicOf(root)
	require.Equal(t, true, ok)
	require.Equal(t, topic, got)
	require.Equal(t, len(want), agg.IndexCount(root))
	require.Equal(t, int(want[0].Descriptor.Required()), agg.Threshold(root))
}

// TestBroadcastAggregateSegmentsNoPeers: a topic without peers is an error, so that the caller sends
// the aggregate whole in time.
func TestBroadcastAggregateSegmentsNoPeers(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	svc, _, _ := aggregatePublisher(t, false)
	chunked, err := svc.BroadcastAggregateSegments(context.Background(), testAggregatePQ(0b1111, 7))
	require.ErrorIs(t, err, ErrSegmentsNoPeers)
	require.Equal(t, false, chunked)
}

// TestBroadcastAggregateSegmentsOurs: our own group opens settled and goes out whatever its votes
// (Silver's settle_ours): under a peer's group of its slot and committee with more votes and no level 2
// yet, our 0b0111 goes as chunks and is not held, where a peer's 0b0111 would be. Our group then
// passed, so published again our 0b0111 is covered by it and goes whole, as in Silver, whose publish
// asks whether a group covers the claim before it looks for the group in its store. An aggregate whose
// group a peer opened, with no level 2 yet and not covered, counts as sent, and none of its chunks goes
// out (Silver's store.find).
func TestBroadcastAggregateSegmentsOurs(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	ctx := context.Background()
	svc, topic, sub := aggregatePublisher(t, true)
	agg := svc.segmentAggregateType

	more, ok := segmentgossip.AggregateClaim(testAggregatePQ(0b1111, 8))
	require.Equal(t, true, ok)
	moreRoot := string(bytes.Repeat([]byte{0xd8}, 32))
	require.Equal(t, true, agg.Open(moreRoot, topic, more, 26, 13, peer.ID("t-peer")))
	held, ok := agg.Held(moreRoot)
	require.Equal(t, true, ok)
	require.Equal(t, false, held, "the peer's group is held")

	ours := testAggregatePQ(0b0111, 9)
	want, err := segmentauth.SegmentMessagesForAggregate(ours, segmentauth.DefaultParams())
	require.NoError(t, err)
	root := string(want[0].Group)
	chunked, err := svc.BroadcastAggregateSegments(ctx, ours)
	require.NoError(t, err)
	require.Equal(t, true, chunked, "our 0b0111 under a peer's 0b1111 before its level 2")
	held, ok = agg.Held(root)
	require.Equal(t, true, ok, "our group's record")
	require.Equal(t, false, held, "our group is held")
	for range want {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		msg, err := sub.Next(c)
		cancel()
		require.NoError(t, err)
		_, seg, _, err := ReadAggregateSegment(msg.GetData())
		require.NoError(t, err)
		require.Equal(t, root, string(seg.Group), "a chunk of another group")
	}

	chunked, err = svc.BroadcastAggregateSegments(ctx, ours)
	require.NoError(t, err)
	require.Equal(t, false, chunked, "our 0b0111 published again, under our passed 0b0111")

	// 0b1001 has a vote that neither our 0b0111 nor anything passed has.
	theirs := testAggregatePQ(0b1001, 10)
	claim, ok := segmentgossip.AggregateClaim(theirs)
	require.Equal(t, true, ok)
	segs, err := segmentauth.SegmentMessagesForAggregate(theirs, segmentauth.DefaultParams())
	require.NoError(t, err)
	theirRoot := string(segs[0].Group)
	require.Equal(t, true, agg.Open(theirRoot, topic, claim, len(segs), int(segs[0].Descriptor.Required()), peer.ID("t-peer")))
	chunked, err = svc.BroadcastAggregateSegments(ctx, theirs)
	require.NoError(t, err)
	require.Equal(t, true, chunked, "an aggregate whose group a peer opened")

	c, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	_, err = sub.Next(c)
	cancel()
	require.NotNil(t, err, "a chunk beyond our 0b0111's")
}
