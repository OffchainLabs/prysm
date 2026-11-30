package p2p

import (
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	"github.com/golang/snappy"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/sirupsen/logrus"
)

// ErrAggregateSegmentMalformed is ReadAggregateSegment's error for a message that is no chunk of the
// aggregate segment topic: one that does not decompress, does not split into an attachment and a
// frame, or whose frame is no attached frame. Its sender is at fault (Silver's InvalidChunkLevel1).
var ErrAggregateSegmentMalformed = errors.New("malformed aggregate segment message")

// ReadAggregateSegment reads a message of the aggregate segment topic, data as it travels: snappy of
// uint16 LE length || attachment || attached frame, as pq-silver f06eaec1c2 sends it. It returns the
// claim the attachment carries (nil for an empty attachment, or one that is no version-1 claim of the
// node's preset: a chunk without a claim), the chunk the frame holds, and the hasher its descriptor
// names. It reads the frame and nothing more: the chunk's group key, proof and descriptor are the
// caller's level 1.
func ReadAggregateSegment(data []byte) ([]byte, *segments.SegmentMessage, segments.Hasher, error) {
	n, err := snappy.DecodedLen(data)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: %w", ErrAggregateSegmentMalformed, err)
	}
	if n > segmentgossip.MaxAggregateMessage {
		return nil, nil, nil, fmt.Errorf("%w: %d bytes decompressed, max %d", ErrAggregateSegmentMalformed, n, segmentgossip.MaxAggregateMessage)
	}
	decoded, err := snappy.Decode(nil, data)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: %w", ErrAggregateSegmentMalformed, err)
	}
	attachment, frame, ok := segmentgossip.SplitAttached(decoded)
	if !ok {
		return nil, nil, nil, fmt.Errorf("%w: no attachment and frame", ErrAggregateSegmentMalformed)
	}
	seg, h, err := segments.UnmarshalAttached(frame)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: %w", ErrAggregateSegmentMalformed, err)
	}
	claim, ok := segmentgossip.ReadAggregateClaim(attachment)
	if !ok {
		claim = nil
	}
	return claim, seg, h, nil
}

// AggregateGroupOpenable says whether a chunk of the aggregate group whose key is group, which passed
// level 1, may join the group's record or open it, claim being the claim its copy carried (nil for
// none). A chunk of a group without a record needs a claim, its own or one noted at a copy's
// admission; a chunk of a group freed lately is taken by none. False while the aggregates' chunk path
// is off.
func (s *Service) AggregateGroupOpenable(group [32]byte, claim []byte) bool {
	if s.segmentAggregateType == nil {
		return false
	}
	return s.segmentAggregateType.Openable(string(group[:]), claim)
}

// AggregateGroupSeen tells the aggregates' path of a group whose chunk passed validation: its claim
// (nil for none, when the record opens with the claim noted at a copy's admission), its count and
// threshold, the topic its chunks travel on, and the peer that sent the chunk, which is told of the
// group. The group's first noting opens its record, which ranks it under the rule, and is logged with
// its key, the slot the path keyed it by, its threshold, count, topic and votes, and whether the rule
// holds it; then the router learns that the group's count is known. A no-op while the aggregates'
// chunk path is off.
func (s *Service) AggregateGroupSeen(group [32]byte, topic string, claim []byte, count, threshold int, from peer.ID) {
	t := s.segmentAggregateType
	if t == nil {
		return
	}
	root := string(group[:])
	if !t.Open(root, topic, claim, count, threshold, from) {
		return
	}
	slot, _ := t.SlotOf(root)
	votes, _ := t.Votes(root)
	held, _ := t.Held(root)
	log.WithFields(logrus.Fields{
		"group": fmt.Sprintf("%#x", group),
		"slot":  slot,
		"k":     threshold,
		"n":     count,
		"topic": topic,
		"votes": votes,
		"held":  held,
	}).Info("Aggregate segment group noted")
	s.pubsub.SeacastHeaderValidated([]string{root})
}
