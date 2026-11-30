package p2p_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/encoder"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/golang/snappy"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
)

// TestMsgIDAggregateSegmentTopic checks the id a node computes on the aggregate segment topic, as
// pq-silver f06eaec1c2 computes it: the chunk's group key and index from the attached frame, then
// the Altair content id over the frame alone, so a chunk's message with its claim and without has
// one id. A message whose data does not split falls back to the content id over the whole
// decompressed data, and the whole aggregate topic keeps the spec's 20 bytes.
func TestMsgIDAggregateSegmentTopic(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	digest := params.ForkDigest(params.BeaconConfig().FuluForkEpoch)
	suffix := encoder.SszNetworkEncoder{}.ProtocolSuffix()
	segTopic := fmt.Sprintf(p2p.AggregateAndProofSegmentTopicFormat, digest) + suffix
	wholeTopic := fmt.Sprintf(p2p.AggregateAndProofSubnetTopicFormat, digest) + suffix
	payloadTopic := fmt.Sprintf(p2p.ExecutionPayloadSegmentTopicFormat, digest) + suffix

	h, err := segments.HasherByID(segments.HashSHA256)
	require.NoError(t, err)
	segs, err := segments.Build(bytes.Repeat([]byte{0x3c, 0x7e}, 3000), segments.Layout{SegmentSize: 1000, Hasher: h, Encoding: segments.EncodingSnappy, Parity: 6})
	require.NoError(t, err)
	require.NoError(t, segments.WithAttachedKey(segs, h))
	seg := segs[4]
	frame, err := seg.MarshalAttached()
	require.NoError(t, err)
	claim := bytes.Repeat([]byte{0x01}, 2800)

	spec20 := func(topic string, data []byte) string {
		d := sha256.New()
		d.Write(params.BeaconConfig().MessageDomainValidSnappy[:])
		d.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(topic))))
		d.Write([]byte(topic))
		d.Write(data)
		return string(d.Sum(nil)[:20])
	}
	want := string(seg.Group) + string(binary.LittleEndian.AppendUint32(nil, seg.Index)) + spec20(segTopic, frame)

	t.Run("a chunk's id with its claim and without", func(t *testing.T) {
		for _, attachment := range [][]byte{nil, claim} {
			msg := segmentgossip.Attach(attachment, frame)
			mid := p2p.MsgID(&pubsubpb.Message{Data: snappy.Encode(nil, msg), Topic: &segTopic})
			require.Equal(t, segmentgossip.MessageIDLen, len(mid))
			require.Equal(t, want, mid)
		}
	})

	t.Run("a message that does not split gets the content id of its data", func(t *testing.T) {
		for _, data := range [][]byte{{9, 0, 1}, segmentgossip.Attach(claim, frame[:50])} {
			mid := p2p.MsgID(&pubsubpb.Message{Data: snappy.Encode(nil, data), Topic: &segTopic})
			require.Equal(t, spec20(segTopic, data), mid)
		}
	})

	t.Run("the whole aggregate topic keeps the spec id", func(t *testing.T) {
		msg := segmentgossip.Attach(nil, frame)
		mid := p2p.MsgID(&pubsubpb.Message{Data: snappy.Encode(nil, msg), Topic: &wholeTopic})
		require.Equal(t, spec20(wholeTopic, msg), mid)
	})

	t.Run("an attached message on the payload's segment topic is no payload segment", func(t *testing.T) {
		msg := segmentgossip.Attach(nil, frame)
		mid := p2p.MsgID(&pubsubpb.Message{Data: snappy.Encode(nil, msg), Topic: &payloadTopic})
		require.Equal(t, spec20(payloadTopic, msg), mid)
	})
}
