package sync

import (
	"context"
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq/timing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification/segmentauth"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	prysmTime "github.com/OffchainLabs/prysm/v7/time"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/sirupsen/logrus"
	"google.golang.org/protobuf/proto"
)

// The bounds of the PQ aggregates' chunk path. Nothing commits to an aggregate's group: the node admits
// the first segmentauth.AggregateGroupsPerSlot new groups of a slot of its clock, as pq-silver f06eaec1c2
// does, and these bound what the reassembler holds.
const (
	// aggregateSegmentSlots is how many slots the reassembler keeps an aggregate's group, delivered or
	// not. The aggregates' type frees a group at the end of the slot of its first chunk, and a chunk of
	// a freed group is ignored before it reaches the reassembler.
	aggregateSegmentSlots = 2
	// aggregateSegmentMaxBytes bounds the chunk bytes the reassembler buffers. A group holds at most
	// its data half, compressed; the groups of aggregateSegmentSlots+2 slots at the admitted count, of
	// aggregates whose proof is 200 KB and does not compress, fit in about 53 MB.
	aggregateSegmentMaxBytes = 128 << 20
)

var errSegmentedAggregateGossipDisabled = errors.New("segmented aggregate gossip is disabled")

// initAggregateSegmentReassembly prepares the PQ aggregates' chunk path when its flag is on: a
// reassembler of its own, so that aggregates never take the payload's places, which admits the first
// AggregateGroupsPerSlot groups of each slot of the node's clock. A nil aggregateReassembler is what
// the aggregate segment validator and the subscriptions check to decide the path is off.
func (s *Service) initAggregateSegmentReassembly() error {
	if !features.Get().EnableSegmentedAggregateGossip {
		return nil
	}
	r, err := segments.NewReassembler(segments.ReassemblerConfig{
		MaxGroups: segmentauth.AggregateGroupsPerSlot * (aggregateSegmentSlots + 2),
		MaxBytes:  aggregateSegmentMaxBytes,
		TTL:       aggregateSegmentSlots * params.BeaconConfig().SlotDuration(),
		Auth:      segmentauth.NewFirstSeenN(s.cfg.clock.CurrentSlot, segmentauth.AggregateGroupsPerSlot),
	})
	if err != nil {
		return err
	}
	s.aggregateReassembler = r
	return nil
}

// aggregatePathOpen is the node's side of the aggregate chunk path's first check: whether it takes
// aggregate chunks at all. While the node is still syncing every chunk is ignored, as aggregates are.
func (s *Service) aggregatePathOpen() (segmentVerdict, error) {
	if s.aggregateReassembler == nil {
		return segmentIgnore, errSegmentedAggregateGossipDisabled
	}
	if s.cfg.initialSync.Syncing() {
		return segmentIgnore, nil
	}
	return segmentAccept, nil
}

// validateAggregateSegment is the aggregate segment topic's gossip validator, a chunk's receive path
// as pq-silver f06eaec1c2's read_chunk has it (crates/gossip/src/handler/seacast/mod.rs:537-617):
//   - level 1 on the frame: the message must split into an attachment and an attached frame, the
//     frame's group key must be its descriptor's, and its proof and descriptor must hold; a chunk
//     that fails is rejected;
//   - a chunk of a group the aggregates' path has no record of needs a claim, the one its copy
//     carries or one noted at a copy's admission; without one it is ignored, with no fault of its
//     sender, and opens nothing; a chunk of a group freed at its slot's end is ignored too;
//   - a new group takes one of the slot's AggregateGroupsPerSlot places, and once they are taken it
//     is ignored, with no fault of its sender;
//   - the path opens the group's record with its claim, ranks it, and takes the sender to be told of
//     it (AggregateGroupSeen).
//
// The chunk that completes its group in the reassembler is followed by the aggregate's decode and the
// aggregate topic's checks (deliverRebuiltGroup), whatever the rule does with the group: a held group
// is delivered as well, as Silver's seacast_deliver does. The router's own decode of the group, the
// type's level 2, settles it under the rule.
func (s *Service) validateAggregateSegment(ctx context.Context, pid peer.ID, msg *pubsub.Message) (pubsub.ValidationResult, error) {
	if pid == s.cfg.p2p.PeerID() {
		return pubsub.ValidationAccept, nil
	}
	if v, err := s.aggregatePathOpen(); v != segmentAccept {
		return v.gossip(), err
	}

	ctx, span := trace.StartSpan(ctx, "sync.validateAggregateSegment")
	defer span.End()

	if msg.Topic == nil {
		return pubsub.ValidationReject, p2p.ErrInvalidTopic
	}
	claim, seg, hasher, err := p2p.ReadAggregateSegment(msg.GetData())
	if err != nil {
		tracing.AnnotateError(span, err)
		return pubsub.ValidationReject, err
	}
	if err := seg.VerifyAttachedGroupKey(hasher); err != nil {
		tracing.AnnotateError(span, err)
		return pubsub.ValidationReject, err
	}
	if err := seg.Verify(hasher); err != nil {
		tracing.AnnotateError(span, err)
		return pubsub.ValidationReject, err
	}
	group := bytesutil.ToBytes32(seg.Group)
	if !s.cfg.p2p.AggregateGroupOpenable(group, claim) {
		return pubsub.ValidationIgnore, nil
	}
	complete, err := s.aggregateReassembler.Add(hasher, seg)
	if err != nil {
		if errors.Is(err, segmentauth.ErrFirstSeenConflict) {
			log.WithError(err).WithField("slot", s.cfg.clock.CurrentSlot()).Debug("Aggregate segment group refused: the slot's places are taken")
		}
		v, err := aggregateAddResult(err)
		tracing.AnnotateError(span, err)
		return v.gossip(), err
	}
	count, threshold := int(seg.Descriptor.Count), int(seg.Descriptor.Required()) // lint:ignore uintcast -- bounded by segments.MaxSegments.
	s.cfg.p2p.AggregateGroupSeen(group, *msg.Topic, claim, count, threshold, pid)
	// The subscriber has nothing to do with the chunk; it needs a message to be handed.
	msg.ValidatorData = &ethpb.ExecutionPayloadSegment{Group: seg.Group, Index: seg.Index}
	if complete == nil {
		return pubsub.ValidationAccept, nil
	}
	digest, err := p2p.ExtractGossipDigest(*msg.Topic)
	if err != nil {
		tracing.AnnotateError(span, err)
		return pubsub.ValidationAccept, nil
	}
	s.deliverRebuiltGroup(ctx, pid, group, seg, digest, complete, count, threshold)
	return pubsub.ValidationAccept, nil
}

// aggregateAddResult maps a reassembler error on an aggregate chunk onto the path's verdict, as the
// payload's does (segmentAddResult), but for a group whose recovered bytes are not the committed ones:
// every chunk proved itself against the root, so the group's publisher is at fault and not the sender
// of the chunk that completed it, and Silver's level 2 fails such a group without a penalty.
func aggregateAddResult(err error) (segmentVerdict, error) {
	if errors.Is(err, segments.ErrCodewordMismatch) {
		return segmentIgnore, err
	}
	return segmentAddResult(err)
}

// deliverRebuiltGroup decodes the aggregate of a group the reassembler completed and runs it through
// the aggregate topic's checks (admitAggregateAndProof), as if it came whole from the sender of the
// chunk that completed it. One line tells of it, with the checks' verdict. An aggregate they accept is
// delivered (deliverRebuiltAggregate). The aggregate's verdict is not the chunk's: the chunk verified
// against its root.
func (s *Service) deliverRebuiltGroup(ctx context.Context, from peer.ID, group [32]byte, seg *segments.SegmentMessage, digest [4]byte, complete []byte, count, threshold int) {
	fields := logrus.Fields{"group": fmt.Sprintf("%#x", group), "k": threshold, "n": count}
	body, err := decodeSegmentedPayload(seg.Descriptor.Encoding, complete)
	if err != nil {
		log.WithError(err).WithFields(fields).Debug("Could not decompress an aggregate rebuilt from segments")
		return
	}
	aggregate, err := aggregateOfDigest(digest)
	if err != nil {
		log.WithError(err).WithFields(fields).Debug("No aggregate type at the segment topic's digest")
		return
	}
	if err := aggregate.UnmarshalSSZ(body); err != nil {
		log.WithError(err).WithFields(fields).Debug("Could not decode an aggregate rebuilt from segments")
		return
	}
	inner := aggregate.AggregateAttestationAndProof()
	if inner == nil || inner.AggregateVal() == nil || inner.AggregateVal().GetData() == nil {
		log.WithFields(fields).Debug("An aggregate rebuilt from segments is incomplete")
		return
	}
	vote := inner.AggregateVal().GetData()
	res, err := s.admitAggregateAndProof(ctx, from, aggregate, prysmTime.Now(), func(d *ethpb.AttestationData, att ethpb.Att) {
		recordSegmentedAggregateReceipt(ctx, group, d, att, len(body))
	})
	fields["slot"] = vote.Slot
	fields["block"] = fmt.Sprintf("%#x", vote.BeaconBlockRoot)
	fields["aggregator"] = inner.GetAggregatorIndex()
	fields["root"] = fmt.Sprintf("%#x", seg.Descriptor.Root)
	fields["verdict"] = verdictName(res)
	rebuilt := log.WithFields(fields)
	if err != nil {
		rebuilt = rebuilt.WithError(err)
	}
	rebuilt.Info("Aggregate rebuilt from segments")
	if res == pubsub.ValidationAccept {
		s.deliverRebuiltAggregate(aggregate)
	}
}

// deliverRebuiltAggregate takes an aggregate the node rebuilt from its chunks and accepted into the
// pool, as the aggregate topic's subscriber saves one. It sends the aggregate on whole on the
// aggregate topic only where the node sends aggregates whole as well as in chunks
// (--seacast-whole-copies): by default it doesn't, as pq-silver's seacast_segments_only has it.
func (s *Service) deliverRebuiltAggregate(aggregate ethpb.SignedAggregateAttAndProof) {
	whole := !features.Get().SeacastAggregatesChunksOnly()
	s.segmentWork.Go(func() {
		slot := aggregate.AggregateAttestationAndProof().AggregateVal().GetData().Slot
		if err := s.beaconAggregateProofSubscriber(s.ctx, aggregate); err != nil {
			log.WithError(err).WithField("slot", slot).Debug("Could not save a rebuilt aggregate")
		}
		if !whole {
			return
		}
		if err := s.cfg.p2p.Broadcast(s.ctx, aggregate); err != nil {
			log.WithError(err).WithField("slot", slot).Debug("Could not relay a rebuilt aggregate")
		}
	})
}

// aggregateSegmentSubscriber is the aggregate segment topic's subscriber: an accepted chunk needs no
// handling of its own, its group's aggregate having been delivered by the validator.
func (*Service) aggregateSegmentSubscriber(_ context.Context, msg proto.Message) error {
	if _, ok := msg.(*ethpb.ExecutionPayloadSegment); !ok {
		return errWrongMessage
	}
	return nil
}

// recordSegmentedAggregateReceipt records, for the PQ timing records, an aggregate rebuilt from its
// chunks: under its own kind, so that it is told apart from one received whole, with its group key as
// its id, at the receipt of the chunk that completed it.
func recordSegmentedAggregateReceipt(ctx context.Context, group [32]byte, data *ethpb.AttestationData, att ethpb.Att, size int) {
	receipt := timing.ReceiptFrom(ctx)
	if receipt == nil {
		return
	}
	root, err := data.HashTreeRoot()
	if err != nil {
		return
	}
	receipt.Received("aggregate_segments", group[:], uint64(data.Slot), uint64(att.GetCommitteeIndex()), nil, att.GetAggregationBits().Count(), size, root)
}

// aggregateOfDigest is an empty signed aggregate of the fork a chunk travelled under, as the aggregate
// topic maps it at that fork's epoch.
func aggregateOfDigest(digest [4]byte) (ethpb.SignedAggregateAttAndProof, error) {
	_, epoch, err := params.ForkDataFromDigest(digest)
	if err != nil {
		return nil, err
	}
	m, ok := p2p.GossipTopicMappings(p2p.AggregateAndProofSubnetTopicFormat, epoch).(ethpb.SignedAggregateAttAndProof)
	if !ok {
		return nil, fmt.Errorf("no signed aggregate type at epoch %d", epoch)
	}
	return m, nil
}

// verdictName is a gossip verdict's name, for logs.
func verdictName(res pubsub.ValidationResult) string {
	switch res {
	case pubsub.ValidationAccept:
		return "accept"
	case pubsub.ValidationReject:
		return "reject"
	case pubsub.ValidationIgnore:
		return "ignore"
	default:
		return fmt.Sprintf("result %d", res)
	}
}
