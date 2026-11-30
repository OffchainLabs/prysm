package p2p

import (
	"context"
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification/segmentauth"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/golang/snappy"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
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

// BroadcastAggregateSegments publishes our own PQ aggregate as the chunks of its group, as pq-silver
// f06eaec1c2's publish does (crates/gossip/src/handler/seacast/mod.rs:885-946), and reports whether
// the aggregate went out as chunks; when it did not, the caller sends it whole. It does not go as
// chunks while the aggregates' chunk path is off, when it covers other than one committee, when it
// has no claim (aggregation bits over 257 bytes), when a group that passed its level 2 has every
// vote of its claim (Covered), or when its group was freed lately. A group the path already
// records was published before, or came from a peer: its chunks are not sent again, and it counts
// as sent, as in Silver. Otherwise the group opens settled and not held, and every chunk goes to the
// router with the claim; the router's write hook gives a peer the claim until the peer is told of
// the group. ErrSegmentsNoPeers reports a topic without peers, before the group opens, and
// ErrSegmentsNotEnqueued a batch that no peer's queue took.
func (s *Service) BroadcastAggregateSegments(ctx context.Context, signed *ethpb.SignedAggregateAttestationAndProofPQ) (bool, error) {
	t := s.segmentAggregateType
	if t == nil || signed == nil || signed.Message == nil || signed.Message.Aggregate == nil {
		return false, nil
	}
	// pq-devnet-1's aggregator covers one committee. Silver's claim holds the bits of one, so an
	// aggregate of more goes whole.
	if signed.Message.Aggregate.CommitteeBits.Count() != 1 {
		return false, nil
	}
	claim, ok := segmentgossip.AggregateClaim(signed)
	if !ok || t.Covered(claim) {
		return false, nil
	}

	ctx, span := trace.StartSpan(ctx, "p2p.BroadcastAggregateSegments")
	defer span.End()

	segs, err := segmentauth.SegmentMessagesForAggregate(signed, segmentauth.DefaultParams())
	if err != nil {
		tracing.AnnotateError(span, err)
		return false, fmt.Errorf("could not segment aggregate: %w", err)
	}
	root := string(segs[0].Group)
	if _, recorded := t.TopicOf(root); recorded {
		return true, nil
	}

	ctx, cancel := context.WithTimeout(ctx, segmentBatchDeadline)
	defer cancel()
	forkDigest, err := s.currentForkDigest()
	if err != nil {
		tracing.AnnotateError(span, err)
		return false, fmt.Errorf("could not retrieve fork digest: %w", err)
	}
	// The full name, with the encoding suffix, as the subscription allowlist holds it.
	fullTopic := fmt.Sprintf(AggregateAndProofSegmentTopicFormat, forkDigest) + s.Encoding().ProtocolSuffix()
	span.SetAttributes(trace.StringAttribute("topic", fullTopic))
	topicHandle, err := s.JoinTopic(fullTopic)
	if err != nil {
		tracing.AnnotateError(span, err)
		return false, fmt.Errorf("could not join aggregate segment topic: %w", err)
	}
	if len(topicHandle.ListPeers()) == 0 {
		return false, ErrSegmentsNoPeers
	}

	d := segs[0].Descriptor
	count, threshold := int(d.Count), int(d.Required()) // lint:ignore uintcast -- bounded by segments.MaxSegments.
	// Our own group: authentic, and its level 2 holds by construction (Silver's settle_ours).
	if !t.Open(root, fullTopic, claim, count, threshold, "") {
		return false, nil
	}
	var batch pubsub.MessageBatch
	for _, seg := range segs {
		frame, err := seg.MarshalAttached()
		if err != nil {
			tracing.AnnotateError(span, err)
			return false, fmt.Errorf("could not frame aggregate chunk: %w", err)
		}
		if err := s.addToBatch(ctx, &batch, fullTopic, snappy.Encode(nil, segmentgossip.Attach(claim, frame))); err != nil {
			tracing.AnnotateError(span, err)
			return false, fmt.Errorf("could not batch aggregate chunk: %w", err)
		}
	}
	s.pubsub.SeacastHeaderValidated([]string{root})
	// The router reports once, from its event loop, after it has tried every peer's queue.
	report := make(chan int, 1)
	if err := s.pubsub.PublishBatch(&batch, pubsub.WithBatchEnqueued(func(peers int) { report <- peers })); err != nil {
		tracing.AnnotateError(span, err)
		return false, fmt.Errorf("could not publish aggregate chunk batch: %w", err)
	}
	if err := awaitEnqueued(ctx, report); err != nil {
		tracing.AnnotateError(span, err)
		return false, err
	}
	groupSlot, _ := t.SlotOf(root)
	votes, _ := t.Votes(root)
	// The slot is the vote's, so that the line matches the validator client's submission by slot
	// and aggregator; groupSlot is the slot the path keys the group by. The descriptor's root is what
	// Silver's "seacast: aggregate from segments" names a group by.
	log.WithFields(logrus.Fields{
		"slot":       signed.Message.Aggregate.Data.Slot,
		"aggregator": signed.Message.AggregatorIndex,
		"group":      fmt.Sprintf("%#x", segs[0].Group),
		"root":       fmt.Sprintf("%#x", d.Root),
		"k":          threshold,
		"n":          count,
		"groupSlot":  groupSlot,
		"topic":      fullTopic,
		"votes":      votes,
	}).Info("Broadcast aggregate segments")
	return true, nil
}
