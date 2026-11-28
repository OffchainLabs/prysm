package p2p

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
)

// TestBroadcastSegmentsAbortedBatch: the source's batch fails at its second segment, which the
// topic's validator rejects when the router validates it locally, after its preprocessing. The
// broadcast returns before the shape notification and the publication: the payload's path never
// notes the group, and the peer gets no segment.
func TestBroadcastSegmentsAbortedBatch(t *testing.T) {
	svc := &Service{
		cfg:                   &Config{},
		genesisTime:           time.Now(),
		genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
	}
	digest, err := svc.currentForkDigest()
	require.NoError(t, err)
	fullTopic := fmt.Sprintf(ExecutionPayloadSegmentTopicFormat, digest) + svc.Encoding().ProtocolSuffix()

	p1 := p2ptest.NewTestP2P(t)
	p2 := p2ptest.NewTestP2P(t)
	p1.Connect(p2)
	svc.host = p1.BHost
	svc.pubsub = p1.PubSub()
	svc.joinedTopics = map[string]*pubsub.Topic{}

	sub, err := p2.SubscribeToTopic(fullTopic)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return len(svc.pubsub.ListPeers(fullTopic)) > 0
	}, 5*time.Second, 10*time.Millisecond, "libp2p mesh did not establish")

	var validated atomic.Int32
	require.NoError(t, svc.pubsub.RegisterTopicValidator(fullTopic, func(context.Context, peer.ID, *pubsub.Message) pubsub.ValidationResult {
		if validated.Add(1) == 2 {
			return pubsub.ValidationReject // the second segment of the batch
		}
		return pubsub.ValidationAccept
	}))

	svc.segmentPayloadType = segmentgossip.NewPayloadType(segmentgossip.PayloadConfig{
		Topics:       []string{fullTopic},
		CurrentTopic: func() string { return "/eth2/ffffffff/execution_payload_segment/ssz_snappy" },
		CurrentSlot:  func() uint64 { return 3 },
		UplinkMbps:   100,
	})
	segs := segmentMessages(t, 500, 64)
	group := string(segs[0].Group)
	err = svc.BroadcastSegments(context.Background(), segs)
	require.ErrorContains(t, "could not batch payload segment", err)
	require.Equal(t, int32(2), validated.Load())

	// Not noted: the type answers for the group with its defaults, the current topic and the
	// largest count.
	topic, _ := svc.segmentPayloadType.TopicOf(group)
	require.Equal(t, "/eth2/ffffffff/execution_payload_segment/ssz_snappy", topic)
	require.Equal(t, segmentgossip.MaxPlainChunks, svc.segmentPayloadType.IndexCount(group))

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err = sub.Next(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
